#!/bin/bash
# drive.sh <claude-binary> <out-dir> <work-dir> [ask|perm|write] — runs one Claude Code release through three short
# scenarios in tmux (a two-question dialog, a Bash permission and a busy turn, a Write permission) and captures the
# screen at named moments (<out-dir>/named/<scenario>-<step>.txt, with the session's registry entry of that moment as
# .json beside it) and every two seconds (<out-dir>/loop/), and each session's transcript at its end
# (<out-dir>/named/<scenario>.jsonl). Each run has a tmux socket of its own, ended at exit. The sessions use the
# cheapest model and the login of CLAUDE_CONFIG_DIR.
bin=$1 out=$2 work=$3 only=${4:-}
cfg=${CLAUDE_CONFIG_DIR:-$HOME/.claude}
sock=zmina-cli-probe-$$
trap 'tmux -L $sock kill-server 2>/dev/null' EXIT
mkdir -p "$out/named" "$out/loop" "$work"

start() { # start <session> <prompt>
  mkdir -p "$work/$1"
  tmux -L "$sock" new-session -d -s "$1" -x 120 -y 40 -c "$work/$1" \
    env -i HOME="$HOME" USER="$USER" LOGNAME="$LOGNAME" PATH="$PATH" TERM=xterm-256color LANG=en_US.UTF-8 \
    CLAUDE_CONFIG_DIR="$cfg" \
    "$bin" --model haiku --permission-mode default --settings '{"disableAllHooks":true}' "$2"
  ( i=0; while tmux -L "$sock" has-session -t "=$1" 2>/dev/null && [ $i -lt 120 ]; do
      i=$((i+1)); tmux -L "$sock" capture-pane -p -J -t "=$1:" > "$out/loop/$1-$(printf %03d $i).txt" 2>/dev/null; sleep 2; done ) &
}
cap() { # cap <session> <step>: the screen, and the registry entry of the claude that draws it (env execs it: the pane's own process)
  tmux -L "$sock" capture-pane -p -J -t "=$1:" > "$out/named/$1-$2.txt"
  cp "$cfg/sessions/$(tmux -L "$sock" display-message -p -t "=$1:" '#{pane_pid}' 2>/dev/null).json" "$out/named/$1-$2.json" 2>/dev/null
}
log() { # log <session>: its transcript, by the id its registry entry names
  id=$(sed -n 's/.*"sessionId" *: *"\([^"]*\)".*/\1/p' "$out/named/$1-"*.json 2>/dev/null | head -1)
  [ -n "$id" ] && cp "$cfg"/projects/*/"$id".jsonl "$out/named/$1.jsonl" 2>/dev/null
}
waitfor() { # waitfor <session> <egrep> <secs>
  for _ in $(seq 1 $(( $3 * 2 ))); do
    tmux -L "$sock" capture-pane -p -J -t "=$1:" 2>/dev/null | grep -Eiq "$2" && return 0; sleep 0.5; done
  echo "$1: no '$2' in $3 s" >> "$out/drive.log"; return 1; }
key() { tmux -L "$sock" send-keys -t "=$1:" "$2"; }
# A directory seen for the first time asks whether it is trusted; later runs in it do not.
trust() { if waitfor "$1" 'trust|Do you want to work|Is this a project' 15; then sleep 1; cap "$1" trust; key "$1" Enter; fi; }

ask() {
  s=ask; start $s "Call AskUserQuestion ONCE with two questions in the same call: first header Pet, options cat, dog, fish; second header Food, options rice, soup, bread. After I answer, reply with one sentence."
  trust $s
  waitfor $s 'enter to select' 90 && { sleep 2; cap $s q1; key $s Down; sleep 1; cap $s q1-down; key $s 2; sleep 2; cap $s q2; key $s 1; sleep 2; cap $s review; key $s Enter; }
  waitfor $s 'one sentence|fish|dog|cat' 5; sleep 12; cap $s answered
  key $s C-c; sleep 0.7; cap $s ctrlc; key $s C-c; sleep 3; log $s
}
perm() {
  s=perm; start $s "Run this exact shell command with the Bash tool and nothing else: ping -c 30 127.0.0.1"
  trust $s
  waitfor $s 'Do you want to proceed' 90 && { sleep 2; cap $s bash-ask; key $s 1; }
  waitfor $s 'esc to interrupt' 30 && { sleep 2; cap $s busy; tmux -L "$sock" send-keys -t "=$s:" -l "draft words"; sleep 1; cap $s busy-typed; sleep 4; cap $s busy2; }
  sleep 30; cap $s done; log $s
}
write() {
  s=write; start $s "Use the Write tool to create note.txt containing the word hello. Do nothing else."
  trust $s
  waitfor $s 'Do you want to (create|make)|Do you want to proceed' 90 && { sleep 2; cap $s write-ask; key $s Escape; sleep 3; cap $s write-esc; }
  sleep 5; cap $s idle; log $s
}
if [ -n "$only" ]; then "$only"; else ask & perm & write & wait %1 %2 %3; fi
