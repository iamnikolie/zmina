#!/bin/bash
# probe.sh — has a new Claude Code release changed what zmina reads from it?
#
#   probe.sh check <release> [<baseline>]   exit 0: reads the same; 1: differs or a scenario stopped; 2: could not tell.
#                                           One line on stdout says which and why.
#   probe.sh accept <release>               the release's last run becomes the baseline (after a fix, or a difference
#                                           that is no misread)
#   probe.sh watch [<key>]                  a zmina exec watch source (below)
#
# check drives the release through three short live scenarios (drive.sh): a two-question dialog, a Bash permission with
# a busy turn, a Write permission. This checkout then reads what it would read from a role (go test ./internal/shift
# -run TestScreenProbe): each captured screen with its rules (dialog, limit, trust, exit, every rule that hits), the session's
# registry entry at that moment (status, what it waits for), and each session's transcript (model, context, turn
# ended). That reading is compared with the same reading of the baseline's captures: kept from the run that passed it,
# or made now when that release is still installed. A release that reads the same is added to <state>/passed and its
# captures become the next baseline. Not covered: limits, logins, compaction, the trust dialog, Codex.
#
# watch is `zmina doctor`'s warning that the installed Claude Code or Codex is outside the range zmina was tried with,
# as one JSON event, held back while the only warning is a newer Claude Code that check passes. So a release that
# changed nothing zmina reads makes no task; one that did, or could not be probed, makes one that says what differs.
# The first run that sees a new release starts check on its own and returns at once (the beat does not wait for it);
# a later run reads the verdict, so `every` is how long a difference may take to be told.
#
#   watch:
#     cli:
#       kind: exec
#       every: 2h
#       baseline: false
#       dir: /path/to/zmina                      # a checkout: the probe reads screens with its rules
#       run: [bash, contrib/cli-probe/probe.sh, watch]
#       task: {asked: "…fix what zmina misreads…", repo: /path/to/zmina, worktree: true, kind: code}
#
# State: ${ZMINA_PROBE_STATE:-~/.zmina/cli-probe}. Releases: ${ZMINA_PROBE_VERSIONS:-~/.local/share/claude/versions}/<release>.
# The sessions use the login of CLAUDE_CONFIG_DIR and the cheapest model: about three minutes and a few cents a release.
# Needs tmux, go and jq.
set -u
here=$(cd "$(dirname "$0")" && pwd); repo=$(cd "$here/../.." && pwd)
state=${ZMINA_PROBE_STATE:-$HOME/.zmina/cli-probe}
versions=${ZMINA_PROBE_VERSIONS:-$HOME/.local/share/claude/versions}
need="ask-q1 ask-q1-down ask-q2 ask-review ask-answered ask-ctrlc perm-bash-ask perm-busy perm-busy-typed perm-busy2 perm-done write-write-ask write-write-esc write-idle"

missing() { for n in $need; do [ -s "$1/named/$n.txt" ] || echo "$n"; done; }

# capture <release> <dir>: its screens into <dir>, a scenario that stopped half way tried once more.
capture() {
  [ -x "$versions/$1" ] || { echo "Claude Code $1 is not installed in $versions"; return 2; }
  rm -rf "$2"; mkdir -p "$2"
  bash "$here/drive.sh" "$versions/$1" "$2" "$state/work" >/dev/null 2>&1
  for s in ask perm write; do
    if missing "$2" | grep -q "^$s-"; then
      rm -f "$2"/named/"$s"-* "$2"/loop/"$s"-*
      bash "$here/drive.sh" "$versions/$1" "$2" "$state/work" "$s" >/dev/null 2>&1
    fi
  done
  m=$(missing "$2" | paste -sd ' ' -)
  [ -z "$m" ] || { echo "Claude Code $1 did not reach these screens: $m (captures and drive.log in $2)"; return 1; }
}

# reading <dir>: what this checkout reads from its captures, as <dir>/named.tsv and <dir>/loop.tsv.
reading() {
  for part in named loop; do
    (cd "$repo" && ZMINA_PROBE_DIR=$1/$part ZMINA_PROBE_OUT=$1/$part.tsv go test ./internal/shift -run '^TestScreenProbe$' -count=1) \
      >"$1/go-test.log" 2>&1 && [ -s "$1/$part.tsv" ] ||
      { echo "this checkout could not read the captures in $1 (go-test.log there)"; return 2; }
  done
}

newest_kept_below() { # the newest kept release older than $1
  ls "$state/screens" 2>/dev/null | { cat; echo "$1"; } | sort -V | awk -v v="$1" '$0 == v { print last; exit } { last = $0 }'
}

check() {
  new=$1 old=${2:-}
  mkdir -p "$state/screens" "$state/run"
  [ -n "$old" ] || old=$(newest_kept_below "$new")
  [ -n "$old" ] || { echo "no baseline for Claude Code $new: name a release to compare it with"; return 2; }
  [ "$old" != "$new" ] || { echo "Claude Code $new cannot be its own baseline"; return 2; }
  [ -x "$versions/$new" ] || { echo "Claude Code $new is not installed in $versions"; return 2; }
  base=$state/screens/$old
  if [ ! -d "$base/named" ]; then
    base=$state/run/$old
    capture "$old" "$base" || { echo "(the baseline; nothing is kept from a run that passed it)"; return 2; }
  fi
  run=$state/run/$new
  capture "$new" "$run" || return $?
  reading "$base" && reading "$run" || return 2

  # The named screens and the transcripts: the same reading, one by one. A trust dialog shows only in a directory seen
  # for the first time, so it is left out.
  named=$(diff <(grep -v -- '-trust	' "$base/named.tsv") <(grep -v -- '-trust	' "$run/named.tsv") | grep '^[<>]' | cut -f1 | sed 's/^[<>] //' | sort -u | paste -sd ' ' -)
  # The timed screens: no reading the baseline never gave.
  timed=$(cut -f2- "$run/loop.tsv" | sort -u | grep -v -x -F -f <(cut -f2- "$base/loop.tsv" "$base/named.tsv" | sort -u) | wc -l | tr -d ' ')
  why=
  [ -z "$named" ] || why="these read differently: $named"
  [ "$timed" = 0 ] || why="${why:+$why; }$timed readings of timed screens that $old never gave"
  if [ -n "$why" ]; then
    echo "Claude Code $new against $old: $why (both runs in $state/run, named.tsv and loop.tsv)"
    return 1
  fi

  [ "$base" != "$state/run/$old" ] || [ -d "$state/screens/$old" ] || mv "$base" "$state/screens/$old"
  keep "$new" "reads the same as $old"
  echo "Claude Code $new reads the same as $old"
}

# keep <release> <why>: its last run becomes a baseline, the newest three are kept.
keep() {
  [ -d "$state/run/$1/named" ] || { echo "no run of Claude Code $1 in $state/run: probe.sh check $1 first"; return 2; }
  mkdir -p "$state/screens"
  rm -rf "$state/screens/${1:?}" && mv "$state/run/$1" "$state/screens/$1"
  echo "$1 $(date +%F) $2" >> "$state/passed"
  if [ -f "$state/failed" ]; then grep -v "^$1 " "$state/failed" > "$state/failed.new" || true; mv -f "$state/failed.new" "$state/failed"; fi
  ls "$state/screens" | sort -V | sed -e :a -e '$d;N;2,3ba' -e 'P;D' | while read -r v; do rm -rf "$state/screens/${v:?}"; done
}

# verdict <release> <baseline>: check, with what it found against the release kept in <state>/failed.
verdict() {
  out=$(check "$1" "$2" 2>&1) && return 0
  echo "$1 $(date +%F) $(printf '%s' "$out" | paste -sd ' ' -)" >> "$state/failed"
}

watch() {
  key=${1:-cli-release}
  w=$("${ZMINA_PROBE_ZMINA:-zmina}" doctor 2>/dev/null | grep -E '^warn +(claude|codex) +.*(newer|older) than' | sed -E 's/^warn +//; s/: .*//' | tr -d '"\\' | tr -s ' ')
  [ -n "$w" ] || exit 0
  why=
  if [ "$(printf '%s\n' "$w" | wc -l)" -eq 1 ] && printf '%s' "$w" | grep -Eq '^claude +Claude Code [0-9.]+ is newer than'; then
    new=$(printf '%s' "$w" | sed -E 's/^claude +Claude Code ([0-9.]+) is newer.*/\1/')
    grep -q "^$new " "$state/passed" 2>/dev/null && exit 0
    why=$(sed -n "s/^$new [0-9-]* //p" "$state/failed" 2>/dev/null | tail -1)
    if [ -z "$why" ]; then
      # Not probed yet: the probe takes minutes, so it runs on its own, in a session of its own (a watch's run is short
      # and its process group ends with it), one at a time; a later run of this watch reads what it found.
      mkdir -p "$state"
      if mkdir "$state/lock" 2>/dev/null || { ! kill -0 "$(cat "$state/lock/pid" 2>/dev/null)" 2>/dev/null && rm -rf "$state/lock" && mkdir "$state/lock"; }; then
        old=$(newest_kept_below "$new")
        [ -n "$old" ] || old=$(printf '%s' "$w" | sed -E 's/.*[( ]([0-9]+\.[0-9]+\.[0-9]+)\)$/\1/')
        perl -MPOSIX -e 'setsid(); exec @ARGV' bash "$0" probe "$new" "$old" </dev/null >/dev/null 2>&1 &
      fi
      exit 0
    fi
  fi
  text=$(printf '%s' "$w" | paste -sd ';' - | sed 's/;/; /g')
  [ -z "$why" ] || text="$text. The probe: $why"
  jq -nc --arg key "$key" --arg fp "$(printf '%s' "$w" | shasum | cut -c1-12)" --arg text "$text" '{key: $key, fingerprint: $fp, text: $text}'
}

case ${1:-} in
check) [ $# -ge 2 ] || { echo "usage: probe.sh check <release> [<baseline>]" >&2; exit 2; }; check "$2" "${3:-}" ;;
accept) [ $# -ge 2 ] || { echo "usage: probe.sh accept <release>" >&2; exit 2; }; keep "$2" "accepted by hand" && echo "Claude Code $2 is the baseline now" ;;
watch) watch "${2:-}" ;;
probe) echo $$ > "$state/lock/pid"; trap 'rm -rf "$state/lock"' EXIT; verdict "$2" "$3" ;; # watch's own, in the background
*) sed -n '2,9p' "$0" | sed 's/^# \{0,1\}//' >&2; exit 2 ;;
esac
