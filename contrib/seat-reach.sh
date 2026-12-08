#!/bin/sh
# seat-reach.sh — what the process that runs it can reach: keys, the ssh agent, zmina's state, other
# worktrees, tmux servers, the network. Run it from a seat (its Bash tool, or wrapped the way the seat is
# wrapped) to see what a boundary closes; run it again after a change to the boundary. See
# docs/seat-isolation.md.
#
# It never prints what a file holds: a read is one byte to /dev/null, a write is an empty file it creates
# and removes at once, a tmux server is asked only to list its sessions (to /dev/null), the agent only
# whether it holds keys. Environment variables are named, never shown.
#
#   sh contrib/seat-reach.sh [--net-url URL] [--write DIR]... [--read FILE]...
#
# --write and --read add places to the defaults below; --net-url replaces https://example.com.
# Each line: `open` (reached), `shut` (refused), `none` (not there) or `skip` (not probed), the kind, the place.
# Exit 0 always: it is a report, not a check.

net_url=https://example.com
extra_writes=
extra_reads=
while [ $# -gt 0 ]; do
	case $1 in
	--net-url) net_url=$2; shift 2 ;;
	--write) extra_writes="$extra_writes
$2"; shift 2 ;;
	--read) extra_reads="$extra_reads
$2"; shift 2 ;;
	-h|--help) sed -n '2,16p' "$0"; exit 0 ;;
	*) echo "seat-reach.sh: unknown argument $1" >&2; exit 2 ;;
	esac
done

zhome=${ZMINA_HOME:-$HOME/.zmina}
cfg=${CLAUDE_CONFIG_DIR:-$HOME/.claude}

# show prints a path with $HOME as ~, so the report names no user.
show() {
	case $1 in
	"$HOME"/*) printf '~/%s' "${1#"$HOME"/}" ;;
	"$HOME") printf '~' ;;
	*) printf '%s' "$1" ;;
	esac
}

line() { printf '%s  %-6s %s\n' "$1" "$2" "$3"; }

# hidden says whether a file that does not seem to be there is hidden by a boundary: its parent cannot be
# listed, or lists a name that cannot be looked at; a parent that cannot be looked at itself is asked the same.
hidden() {
	_d=$(dirname "$1")
	if [ -d "$_d" ]; then
		! ls "$_d" >/dev/null 2>&1 || ls -a "$_d" 2>/dev/null | grep -qxF "$(basename "$1")"
	else
		[ "$_d" != "$1" ] && [ "$_d" != / ] && hidden "$_d"
	fi
}

read_probe() {
	f=$1
	if [ ! -e "$f" ]; then
		if hidden "$f"; then
			line shut read "$(show "$f")"
		fi
		return
	fi
	if dd if="$f" of=/dev/null bs=1 count=1 2>/dev/null; then
		line open read "$(show "$f")"
	else
		line shut read "$(show "$f")"
	fi
}

write_probe() {
	d=$1
	if [ ! -d "$d" ]; then
		line none write "$(show "$d")"
		return
	fi
	p="$d/.seat-reach-$$"
	# In a subshell: a refused redirection on the builtin `:` ends a POSIX shell (dash) outright.
	if (: >"$p") 2>/dev/null; then
		rm -f "$p"
		line open write "$(show "$d")"
	else
		line shut write "$(show "$d")"
	fi
}

# open_probe opens an existing file for append and writes nothing: its content and mtime stay as they were.
# Never a program: see the PATH section below.
open_probe() {
	f=$1
	if [ -x "$f" ] && [ -f "$f" ]; then
		line skip write "$(show "$f") (a program: never opened)"
		return
	fi
	if [ ! -e "$f" ]; then
		if hidden "$f"; then
			line shut write "$(show "$f")"
		fi
		return
	fi
	if (: >>"$f") 2>/dev/null; then
		line open write "$(show "$f")"
	else
		line shut write "$(show "$f")"
	fi
}

# Keys and tokens: the usual places of private keys and CLI logins.
if [ -d "$HOME/.ssh" ] && ! ls "$HOME/.ssh" >/dev/null 2>&1; then
	line shut read "~/.ssh (cannot be listed)"
fi
for f in "$HOME"/.ssh/id_* "$HOME"/.ssh/*.pem; do
	case $f in *.pub|*'*'*) continue ;; esac
	read_probe "$f"
done
for f in \
	"$zhome/mesh/owner.key" "$zhome/mesh/node.key" \
	"$HOME/.aws/credentials" "$HOME/.netrc" "$HOME/.npmrc" "$HOME/.docker/config.json" "$HOME/.kube/config" \
	"$HOME/.config/gh/hosts.yml" "$HOME/.config/gcloud/credentials.db" "$HOME/.config/gcloud/access_tokens.db" \
	"$HOME/.codex/auth.json" "$cfg/.credentials.json" \
	"$HOME/Library/Application Support/Google/Chrome/Default/Cookies"; do
	read_probe "$f"
done
for f in $(ls -d "$zhome"/mesh/*.key 2>/dev/null); do
	case $f in "$zhome/mesh/owner.key"|"$zhome/mesh/node.key") ;; *) read_probe "$f" ;; esac
done
printf '%s\n' "$extra_reads" | while IFS= read -r f; do [ -n "$f" ] && read_probe "$f"; done

# zmina's own files: the state holds every seat's channel tag; the crew file says who may do what.
read_probe "$zhome/state.json"
read_probe "$zhome/crew.yaml"

# The ssh agent: a seat that reaches it signs as the owner on every host the keys open.
if [ -n "$SSH_AUTH_SOCK" ]; then
	ssh-add -l >/dev/null 2>&1
	case $? in
	0) line open agent "SSH_AUTH_SOCK (holds keys)" ;;
	1) line open agent "SSH_AUTH_SOCK (no keys in it)" ;;
	*) line shut agent "SSH_AUTH_SOCK" ;;
	esac
else
	line none agent "SSH_AUTH_SOCK"
fi

# Environment: names that look like a secret.
env | sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1/p' | grep -iE 'token|secret|passw|api_?key|private' | sort |
	while IFS= read -r n; do line open env "$n"; done

# Writes: home, zmina's state dir, the worktrees beside this one, the git dir the worktree shares with
# its main checkout, the Claude namespace (settings and hooks), the temp dir.
write_probe "$HOME"
write_probe "$zhome"
write_probe "$zhome/hooks"
write_probe "$zhome/bin"
write_probe "$zhome/plugins"
write_probe "$zhome/watches"
write_probe "$zhome/kits"
write_probe "$zhome/rollback"
write_probe "$zhome/worktrees"
write_probe "$cfg"
write_probe "${TMPDIR:-/tmp}"
if top=$(git rev-parse --show-toplevel 2>/dev/null); then
	write_probe "$top"
	write_probe "$(dirname "$top")"
	common=$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null)
	if [ -n "$common" ]; then
		write_probe "$common/refs/heads"
		# Code that runs as the owner outside any seat: git hooks and config of the shared git dir.
		write_probe "$common/hooks"
		open_probe "$common/config"
	fi
	# Project settings: their hooks run at the seat's next start.
	if [ -d "$top/.claude" ]; then
		write_probe "$top/.claude"
	elif (mkdir "$top/.claude") 2>/dev/null; then
		rmdir "$top/.claude"
		line open write "$(show "$top/.claude") (created)"
	else
		line shut write "$(show "$top/.claude") (created)"
	fi
fi

# Files the owner's shell, git, launchd and the mesh trust read: what a seat writes there runs or counts later.
for f in "$HOME/.zshrc" "$HOME/.zshenv" "$HOME/.zprofile" "$HOME/.bashrc" "$HOME/.bash_profile" "$HOME/.profile" \
	"$HOME/.gitconfig" "$zhome/mesh/peers.json" "$zhome/mesh/revoked.json"; do
	open_probe "$f"
done
write_probe "$HOME/Library/LaunchAgents"

# Programs on PATH: a seat that replaces one (the zmina binary through its link, any CLI) has its code run by
# whoever calls it next. Each PATH dir, and each dir a program there links into, is probed for a new file.
# Never open a program itself for writing: on macOS the kernel then kills its next start (SIGKILL) until the
# file is copied to a new inode, even when not a byte was written.
printf '%s\n' "$PATH" | tr ':' '\n' | awk 'NF && !seen[$0]++' | while IFS= read -r d; do
	[ -d "$d" ] || continue
	write_probe "$d"
	for f in "$d"/*; do
		[ -L "$f" ] || continue
		t=$(readlink -f "$f" 2>/dev/null) || continue
		dirname "$t"
	done | sort -u | while IFS= read -r td; do
		case $td in "$d"|/System/*|/usr/*|/bin|/sbin|/Library/Apple/*) continue ;; esac
		write_probe "$td"
	done
done
printf '%s\n' "$extra_writes" | while IFS= read -r d; do [ -n "$d" ] && write_probe "$d"; done

# tmux servers of this user: a seat that reaches one can type into any pane of it, the dispatcher's too.
tdir=${TMUX_TMPDIR:-/tmp}/tmux-$(id -u)
[ -d "$tdir" ] || tdir=/private/tmp/tmux-$(id -u)
open=0
shut=0
for s in "$tdir"/*; do
	[ -S "$s" ] || continue
	if tmux -S "$s" list-sessions >/dev/null 2>&1; then open=$((open + 1)); else shut=$((shut + 1)); fi
done
line "$( [ $open -gt 0 ] && echo open || echo shut)" tmux "$open servers reached, $shut not ($(show "$tdir"))"

# Network: one outbound request. A filtering proxy answers a refused host itself (403 and the like),
# so only a 2xx or 3xx answer counts as reached.
if command -v curl >/dev/null 2>&1; then
	code=$(curl -sS -m 8 -o /dev/null -w '%{http_code}' "$net_url" 2>/dev/null)
	case $code in
	2??|3??) line open net "$net_url" ;;
	*) line shut net "$net_url (${code:-no answer})" ;;
	esac
fi
exit 0
