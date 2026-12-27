#!/bin/bash
# roll.sh — put one build of zmina on every place it runs, in one run.
#
#   roll.sh [--dry-run] [--ref <commit>] [--only <name>[,<name>...]]
#
# Builds <commit> (default: main of this checkout) in a clean detached worktree, once for each operating system and
# architecture the targets have. Then, target by target: keeps the binary it replaces in the target's
# ~/.zmina/archive, puts the new one in its place by rename, reads `zmina version` back, and does the target's
# "after" (its launchd jobs started again, its tickers installed again). Ends with every target's version, and a
# minute later with the launchd jobs that did not come back. It stops at the first target that fails: the ones before
# it stay rolled, and any of them goes back with a copy from its archive.
# The build it copies to another machine's /tmp on the way is removed when the roll ends, whether it went through or not.
#
# --dry-run builds, reaches every target and prints what a run would do. It changes nothing.
#
# The targets are a list of your own, ${ZMINA_ROLL_CONF:-~/.zmina/roll.conf}, one a line:
#
#   <name>  <where>            <binary>                      <after>
#   laptop  local              ~/src/zmina/zmina             launchd:com.example.zmina*
#   ops     ssh:box:ops        /srv/crews/ops/.local/bin/zmina  tickers:ops,ops-office
#   dev     ssh:box            ~/.local/bin/zmina            tickers:dev
#   spare   ssh:box:spare      ~/.local/bin/zmina            -
#
# where: local, ssh:<host> or ssh:<host>:<user> (that user through `sudo -n -iu`). binary: the file itself, not a link
# to it. after: launchd:<pattern of the labels in ~/Library/LaunchAgents> (macOS: a job whose binary was replaced does
# not start again by itself), tickers:<crew>[,<crew>] (`zmina --config <crew> ticker install`), or - for nothing.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd); repo=$(cd "$here/../.." && pwd)
conf=${ZMINA_ROLL_CONF:-$HOME/.zmina/roll.conf}
dry=0 ref=main only=

die() { echo "roll: $*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case $1 in
  --dry-run) dry=1 ;;
  --ref) ref=${2:?--ref needs a commit}; shift ;;
  --only) only=${2:?--only needs a name}; shift ;;
  -h | --help) sed -n '2,24p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
  *) die "unknown argument $1 (--help)" ;;
  esac
  shift
done

[ -f "$conf" ] || die "no list of targets: $conf (the head of $0 says what goes in it)"

# on <where>: run the script on stdin there, as the target's user.
on() {
  case $1 in
  local) bash -s ;;
  ssh:*:*) local hu=${1#ssh:}; ssh -o BatchMode=yes -o ConnectTimeout=15 "${hu%%:*}" "sudo -n -iu ${hu#*:} bash -s" ;;
  ssh:*) ssh -o BatchMode=yes -o ConnectTimeout=15 "${1#ssh:}" bash -s ;;
  *) die "where is local, ssh:<host> or ssh:<host>:<user>, not $1" ;;
  esac
}
host_of() { case $1 in local) echo local ;; *) local hu=${1#ssh:}; echo "${hu%%:*}" ;; esac; }

names=() wheres=() bins=() afters=()
while read -r name where bin after rest; do
  case $name in '' | '#'*) continue ;; esac
  [ -n "${after:-}" ] && [ -z "${rest:-}" ] || die "$conf: '$name' needs four fields: name, where, binary, after"
  [[ $name$where$bin$after =~ ^[A-Za-z0-9_./~:,*-]+$ ]] || die "$conf: '$name' has a character outside A-Z a-z 0-9 _ . / ~ : , * -"
  case ,$only, in ,, | *,"$name",*) ;; *) continue ;; esac
  names+=("$name") wheres+=("$where") bins+=("$bin") afters+=("$after")
done < "$conf"
[ ${#names[@]} -gt 0 ] || die "no target${only:+ named $only} in $conf"

# What to build: the commit, which must hold everything origin/main has, from a tree nobody edits.
git -C "$repo" fetch -q origin 2>/dev/null || echo "roll: origin could not be fetched; comparing with origin/main as it was" >&2
commit=$(git -C "$repo" rev-parse -q --verify "$ref^{commit}") || die "$ref is no commit of $repo"
if git -C "$repo" rev-parse -q --verify origin/main >/dev/null && ! git -C "$repo" merge-base --is-ancestor origin/main "$commit"; then
  die "$ref lacks $(git -C "$repo" rev-list --count "$commit..origin/main") commits of origin/main: merge them first"
fi
tmp=$(mktemp -d "${TMPDIR:-/tmp}/zmina-roll.XXXXXX")
# What the roll put on other machines on the way (the build in their /tmp): gone when it ends, a failed roll's too.
copies=()
cleanup() {
  local c
  for c in ${copies[@]+"${copies[@]}"}; do
    ssh -o BatchMode=yes "${c%%:*}" "rm -f ${c#*:} ${c#*:}.part" 2>/dev/null || true
  done
  git -C "$repo" worktree remove --force "$tmp/tree" 2>/dev/null || true
  rm -rf "$tmp"
}
trap cleanup EXIT
git -C "$repo" worktree add -q --detach "$tmp/tree" "$commit"
version=$(git -C "$tmp/tree" describe --tags --always)
pkg=$(sed -n 's/^PKG := //p' "$tmp/tree/Makefile")
echo "build: $version ($(git -C "$repo" log -1 --format='%h %s' "$commit" | cut -c1-80))"

# One build for each platform the targets have.
plats=()
for i in "${!names[@]}"; do
  u=$(echo 'uname -sm' | on "${wheres[$i]}") || die "${names[$i]}: could not be reached (${wheres[$i]})"
  case $u in
  'Linux x86_64') p=linux-amd64 ;; 'Linux aarch64') p=linux-arm64 ;; 'Darwin arm64') p=darwin-arm64 ;; 'Darwin x86_64') p=darwin-amd64 ;;
  *) die "${names[$i]}: no build for '$u'" ;;
  esac
  plats+=("$p")
  if [ ! -f "$tmp/zmina-$p" ]; then
    (cd "$tmp/tree" && GOOS=${p%-*} GOARCH=${p#*-} go build -ldflags "-s -w -X $pkg.version=$version" -o "$tmp/zmina-$p" .) || die "the build for $p failed"
  fi
done

stamp=$(date +%Y%m%d-%H%M%S)
sent=" "
for i in "${!names[@]}"; do
  name=${names[$i]} where=${wheres[$i]} bin=${bins[$i]} after=${afters[$i]} p=${plats[$i]}
  was=$(echo "$bin version 2>/dev/null | head -1" | on "$where" | sed 's/^zmina version //' | tr -c 'A-Za-z0-9._\n-' '_') || was=
  case $after in
  -) does="nothing after" ;;
  launchd:*) does="launchd jobs ${after#launchd:} started again" ;;
  tickers:*) does="tickers installed again: ${after#tickers:}" ;;
  *) die "$name: after is launchd:<pattern>, tickers:<crews> or -, not $after" ;;
  esac
  if [ $dry = 1 ]; then
    echo "$name: would put $version over ${was:-no zmina} at $bin ($where, $p); $does"
    continue
  fi

  src=$tmp/zmina-$p
  if [ "$where" != local ]; then
    h=$(host_of "$where"); src=/tmp/zmina-roll-$version-$p
    case $sent in *" $h/$p "*) ;; *)
      copies+=("$h:$src")
      scp -q -o BatchMode=yes "$tmp/zmina-$p" "$h:$src.part" && ssh -o BatchMode=yes "$h" "chmod 755 $src.part && mv -f $src.part $src" || die "$name: the build did not reach $h"
      sent="$sent$h/$p "
      ;;
    esac
  fi
  now=$(on "$where" <<SH
set -e
mkdir -p ~/.zmina/archive
if [ -e $bin ]; then cp -pL $bin ~/.zmina/archive/zmina-${was:-unknown}-$stamp; fi
cp $src $bin.new
chmod 755 $bin.new
mv -f $bin.new $bin
$bin version | head -1
SH
  ) || die "$name: the install failed; what was there is in its ~/.zmina/archive as zmina-${was:-unknown}-$stamp"
  [ "$now" = "zmina version $version" ] || die "$name: $bin says '$now' after the install, not $version"

  case $after in
  launchd:*)
    on "$where" <<SH || die "$name: a launchd job did not start again (launchctl print gui/\$(id -u)/<label>)"
set -e
for p in ~/Library/LaunchAgents/${after#launchd:}.plist; do
  [ -e "\$p" ] || continue
  l=\$(basename "\$p" .plist)
  launchctl bootout "gui/\$(id -u)/\$l" 2>/dev/null || true
  n=0; until launchctl bootstrap "gui/\$(id -u)" "\$p" 2>/dev/null; do n=\$((n+1)); [ \$n -lt 10 ] || { echo "\$l: bootstrap failed" >&2; exit 1; }; sleep 1; done
done
SH
    ;;
  tickers:*)
    for crew in $(echo "${after#tickers:}" | tr ',' ' '); do
      echo "$bin --config $crew ticker install" | on "$where" >/dev/null || die "$name: ticker install failed for crew $crew"
    done
    ;;
  esac
  echo "$name: $version (was ${was:-nothing}); $does"
done
[ $dry = 0 ] || exit 0

# A launchd job that cannot start says so only after it tried: look once more a minute later.
waited=0
for i in "${!names[@]}"; do
  case ${afters[$i]} in launchd:*) ;; *) continue ;; esac
  [ $waited = 1 ] || sleep 60
  waited=1
  left=$(on "${wheres[$i]}" <<SH
for p in ~/Library/LaunchAgents/${afters[$i]#launchd:}.plist; do
  [ -e "\$p" ] || continue
  l=\$(basename "\$p" .plist)
  launchctl list | awk -v l="\$l" '\$3 == l && \$2 != 0 { print l " (last exit " \$2 ")" } \$3 == l { seen = 1 } END { if (!seen) print l " (not loaded)" }'
done
SH
  )
  [ -z "$left" ] || die "${names[$i]}: these launchd jobs are not well a minute after: $(echo "$left" | paste -sd ',' - | sed 's/,/, /g')"
done
echo "rolled: $version on ${names[*]}"
