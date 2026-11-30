package state

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"regexp"
	"slices"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/z-fenix/mulix-coding/internal/flow"
)

var legacyLiteralHeader = regexp.MustCompile(`^( *)(- )?([a-z_0-9]+: )?(?:!!binary )?\|(4?)[+-]?$`)

func decodeStateYAML(data []byte) (flow.State, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var s flow.State
	if err := dec.Decode(&s); err != nil {
		return flow.State{}, err
	}
	var extra yaml.Node
	switch err := dec.Decode(&extra); err {
	case io.EOF:
		return s, nil
	case nil:
		return flow.State{}, fmt.Errorf("expected exactly one YAML state document")
	default:
		return flow.State{}, fmt.Errorf("invalid content after the YAML state document: %w", err)
	}
}

func decodeState(data []byte) (flow.State, error) {
	s, err := decodeStateYAML(data)
	if err == nil {
		return s, nil
	}
	repaired := repairLegacyIndent(data)
	if repaired == nil {
		return s, err
	}
	recovered, recoveryErr := decodeStateYAML(repaired)
	if recoveryErr != nil {
		return s, err
	}
	// The repair rules describe the old emitter, not arbitrary invalid YAML.
	legacy, recoveryErr := yaml.Marshal(recovered)
	if recoveryErr != nil || !bytes.Equal(legacy, data) {
		return s, err
	}
	return recovered, nil
}

func repairLegacyIndent(data []byte) []byte {
	const legacyIndent = 4
	var repaired []byte
	contentColumn, offset, copied := 0, 0, 0
	pendingHintOffset := -1
	var pendingHint byte
	// Edits refer to the original bytes: an inserted hint must not shift the
	// offset of a replacement later in the file.
	writeHint := func(at, oldWidth int, hint byte) {
		repaired = append(repaired, data[copied:at]...)
		repaired = append(repaired, hint)
		copied = at + oldWidth
	}
	for line := range bytes.SplitAfterSeq(data, []byte("\n")) {
		start := offset
		offset += len(line)
		line = bytes.TrimSuffix(line, []byte("\n"))
		column := len(line) - len(bytes.TrimLeft(line, " "))
		if contentColumn != 0 && (column >= contentColumn || len(bytes.TrimSpace(line)) == 0) {
			// A Tab at or past the body indentation is content, even on an
			// otherwise blank line. The old implicit header did not say so.
			if pendingHintOffset >= 0 && column >= contentColumn && column < len(line) && line[column] == '\t' {
				writeHint(pendingHintOffset, 0, pendingHint)
				pendingHintOffset = -1
			}
			continue
		}
		contentColumn = 0
		pendingHintOffset = -1
		header := legacyLiteralHeader.FindSubmatchIndex(line)
		if header == nil || header[4] < 0 && header[6] < 0 {
			continue
		}
		// Legacy mapping values aligned to the next four-space boundary,
		// while scalar sequence items advanced two spaces after the dash.
		contentColumn = column + 2
		if keyColumn := header[6]; keyColumn >= 0 {
			column = keyColumn
			contentColumn = column + legacyIndent - column%legacyIndent
		}
		indent := contentColumn - column
		if header[8] == header[9] {
			pendingHintOffset = start + header[8]
			pendingHint = '0' + byte(indent)
		} else if indent == 2 {
			writeHint(start+header[8], 1, '2')
		}
	}
	if repaired == nil {
		return nil
	}
	return append(repaired, data[copied:]...)
}

func marshalStateYAML(value any) ([]byte, error) {
	var data bytes.Buffer
	encoder := yaml.NewEncoder(&data)
	encoder.SetIndent(2)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
}

func encodeStateYAML(s flow.State) ([]byte, error) {
	if len(s.QualityRuns) == 0 {
		return marshalStateYAML(s)
	}
	// Build the YAML structure without raw argv or output values: the default
	// emitter can turn leading tabs in multiline strings into invalid blocks.
	withoutArgvAndOutput := s
	withoutArgvAndOutput.QualityRuns = slices.Clone(s.QualityRuns)
	for i, run := range s.QualityRuns {
		suites := slices.Clone(run.Suites)
		for j := range suites {
			if len(suites[j].Command) != 0 {
				suites[j].Command = []string{}
			}
			suites[j].Output = ""
		}
		withoutArgvAndOutput.QualityRuns[i].Suites = suites
	}
	data, err := marshalStateYAML(withoutArgvAndOutput)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	runs := yamlMappingValue(doc.Content[0], "quality_runs")
	if runs == nil || len(runs.Content) != len(s.QualityRuns) {
		return nil, fmt.Errorf("could not encode quality run nodes")
	}
	for i, run := range s.QualityRuns {
		suites := yamlMappingValue(runs.Content[i], "suites")
		if suites == nil || len(suites.Content) != len(run.Suites) {
			return nil, fmt.Errorf("could not encode quality suite nodes")
		}
		for j, suite := range run.Suites {
			node := suites.Content[j]
			if len(suite.Command) != 0 {
				command := yamlMappingValue(node, "command")
				if command == nil || command.Kind != yaml.SequenceNode {
					return nil, fmt.Errorf("could not encode quality suite command sequence")
				}
				command.Style = 0
				command.Content = make([]*yaml.Node, len(suite.Command))
				for k, arg := range suite.Command {
					command.Content[k] = stateStringNode(arg)
				}
			}
			if suite.Output != "" {
				key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "output"}
				node.Content = append(node.Content, key, stateStringNode(suite.Output))
			}
		}
	}
	return marshalStateYAML(&doc)
}

func stateStringNode(text string) *yaml.Node {
	node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: text}
	if !utf8.ValidString(text) {
		node.Tag = "!!binary"
		node.Value = base64.StdEncoding.EncodeToString([]byte(text))
	}
	return node
}

func yamlMappingValue(node *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}
