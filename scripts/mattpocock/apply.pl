# apply.pl TARGET PATCH: rewrite TARGET with the blocks of PATCH.
#
# A block replaces one passage of the upstream text:
#
#   @@ upstream
#   <the passage, whole lines>
#   @@ mulix
#   <what takes its place; nothing drops the passage>
#   @@ end
#
# Every passage must occur exactly once in the upstream text, and no two may
# overlap. Otherwise nothing is written. Lines between blocks are comments; one
# that looks like a marker is a mistyped one.
use strict;
use warnings;

my ($target, $patch) = @ARGV;
sub slurp {
  open my $in, '<:raw', $_[0] or die "sync-mattpocock: $_[0]: $!\n";
  local $/;
  my $text = <$in>;
  $text =~ s/\r\n/\n/g;
  return $text;
}
my ($text, $side, $line, @blocks) = (slurp($target), '', 0);
for (split /^/, slurp($patch)) {
  $line++;
  if (/^\@\@ (\w+)$/) {
    my %after = (upstream => '', mulix => 'upstream', end => 'mulix');
    die "sync-mattpocock: $patch:$line: unexpected \@\@ $1\n" unless ($after{$1} // '-') eq $side;
    push @blocks, { line => $line, upstream => '', mulix => '' } if $1 eq 'upstream';
    $side = $1 eq 'end' ? '' : $1;
  } elsif (/^\s*\@\@/) {
    die "sync-mattpocock: $patch:$line: malformed marker\n";
  } elsif ($side) {
    $blocks[-1]{$side} .= $_;
  }
}
die "sync-mattpocock: $patch holds no complete block\n" if $side || !@blocks;

for my $b (@blocks) {
  my ($count, $at) = (0, -1);
  while (length $b->{upstream} && ($at = index "\n$text", "\n$b->{upstream}", $at + 1) >= 0) {
    $b->{at} = $at;
    $count++;
  }
  die "sync-mattpocock: $patch:$b->{line}: patch matched $count times (want 1)\n" unless $count == 1;
}
my ($out, $done) = ('', 0);
for my $b (sort { $a->{at} <=> $b->{at} } @blocks) {
  die "sync-mattpocock: $patch:$b->{line}: patch overlaps another\n" if $b->{at} < $done;
  $out .= substr($text, $done, $b->{at} - $done) . $b->{mulix};
  $done = $b->{at} + length $b->{upstream};
}
open my $file, '>:raw', $target or die "sync-mattpocock: $target: $!\n";
print $file $out . substr($text, $done);
close $file or die "sync-mattpocock: $target: $!\n";
