#!/usr/bin/env bash
# check-secrets.sh -- scan what you're about to publish for secrets,
# internal hostnames and personal email addresses.
#
#   hack/check-secrets.sh                 commits in origin/main..HEAD (run before every push)
#   hack/check-secrets.sh --range A..B    commits in another range
#   hack/check-secrets.sh --stdin         text on stdin (a PR body or comment before `gh` posts it)
#   hack/check-secrets.sh --no-email-check  skip the noreply-email check (CI use)
#
# What it checks:
#   1. gitleaks (pinned version, repo .gitleaks.toml) over the commits or the text.
#   2. Forbidden patterns: internal domains and hostnames that must never be
#      published. They are NOT in this repo (committing them would publish
#      them). They come from $CHECK_SECRETS_FORBIDDEN_PATTERNS and/or
#      $AGENTHIVE_FORBIDDEN_PATTERNS (newline-separated) and/or the file
#      ${XDG_CONFIG_HOME:-$HOME/.config}/agenthive/forbidden-patterns (one per
#      line, # comments allowed). Agents running in AgentHive use
#      CHECK_SECRETS_FORBIDDEN_PATTERNS: AgentHive reserves env names that
#      start with AGENTHIVE_, so an env credential can't set the other one.
#      Matching is fixed-string and case-insensitive. In commit mode, commit
#      messages, author/committer names and added lines are checked. Matches
#      are reported by pattern number and location, never by value.
#   3. Commit mode only: author and committer emails must be GitHub noreply
#      addresses (...@users.noreply.github.com, or noreply@github.com, the
#      committer of merges made on github.com), so no personal address goes
#      public. Add more allowed addresses with $AGENTHIVE_ALLOWED_EMAILS
#      (space-separated). Skipped with --no-email-check.
#
# Exit status: 0 clean, 1 findings, 2 usage or tool error.
#
# gitleaks: uses $GITLEAKS if set, else `gitleaks` on PATH if it is the pinned
# version, else downloads the pinned release into
# ${XDG_CACHE_HOME:-$HOME/.cache}/agenthive/ and checks its SHA-256.
set -euo pipefail

GITLEAKS_VERSION=8.30.1
declare -A GITLEAKS_SHA256=(
  [linux_x64]=551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb
  [linux_arm64]=e4a487ee7ccd7d3a7f7ec08657610aa3606637dab924210b3aee62570fb4b080
  [darwin_x64]=dfe101a4db2255fc85120ac7f3d25e4342c3c20cf749f2c20a18081af1952709
  [darwin_arm64]=b40ab0ae55c505963e365f271a8d3846efbc170aa17f2607f13df610a9aeb6a5
)

die() { echo "check-secrets: $*" >&2; exit 2; }

usage() { sed -n '2,/^set -euo/p' "$0" | sed '$d; s/^# \{0,1\}//'; }

MODE=commits
RANGE=origin/main..HEAD
SKIP_EMAIL=0
while (($#)); do
  case $1 in
    --range) (($# >= 2)) || die 'missing --range value'; RANGE=$2; shift 2 ;;
    --stdin) MODE=stdin; shift ;;
    --no-email-check) SKIP_EMAIL=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown argument: $1 (see --help)" ;;
  esac
done

ROOT=$(git rev-parse --show-toplevel 2>/dev/null) || die 'run inside the agenthive git repository'
CONFIG=$ROOT/.gitleaks.toml
[[ -f $CONFIG ]] || die "missing $CONFIG"

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

# --- gitleaks binary ---------------------------------------------------------
find_gitleaks() {
  if [[ -n ${GITLEAKS:-} ]]; then echo "$GITLEAKS"; return; fi
  if command -v gitleaks >/dev/null 2>&1 && [[ $(gitleaks version 2>/dev/null) == *"$GITLEAKS_VERSION"* ]]; then
    command -v gitleaks; return
  fi
  local os arch platform cache tarball url sum
  case $(uname -s) in Linux) os=linux ;; Darwin) os=darwin ;; *) die "unsupported OS $(uname -s): set GITLEAKS" ;; esac
  case $(uname -m) in x86_64|amd64) arch=x64 ;; aarch64|arm64) arch=arm64 ;; *) die "unsupported arch $(uname -m): set GITLEAKS" ;; esac
  platform=${os}_${arch}
  cache=${XDG_CACHE_HOME:-$HOME/.cache}/agenthive/gitleaks-$GITLEAKS_VERSION-$platform
  if [[ ! -x $cache/gitleaks ]]; then
    mkdir -p "$cache"
    tarball=gitleaks_${GITLEAKS_VERSION}_${platform}.tar.gz
    url=https://github.com/gitleaks/gitleaks/releases/download/v$GITLEAKS_VERSION/$tarball
    echo "check-secrets: downloading gitleaks $GITLEAKS_VERSION ($platform)" >&2
    curl -fsSL -o "$TMP/$tarball" "$url" || die "download failed: $url"
    sum=$( (sha256sum "$TMP/$tarball" 2>/dev/null || shasum -a 256 "$TMP/$tarball") | cut -d' ' -f1)
    [[ $sum == "${GITLEAKS_SHA256[$platform]}" ]] || die "checksum mismatch for $tarball"
    tar -xzf "$TMP/$tarball" -C "$cache" gitleaks
  fi
  echo "$cache/gitleaks"
}

# --- forbidden patterns --------------------------------------------------------
PATTERNS=$TMP/patterns
{
  printf '%s\n' "${CHECK_SECRETS_FORBIDDEN_PATTERNS:-}"
  printf '%s\n' "${AGENTHIVE_FORBIDDEN_PATTERNS:-}"
  f=${XDG_CONFIG_HOME:-$HOME/.config}/agenthive/forbidden-patterns
  [[ -r $f ]] && cat "$f" || true
} | sed 's/#.*//; s/^[[:space:]]*//; s/[[:space:]]*$//' | awk 'NF' | sort -u > "$PATTERNS"
NPAT=$(wc -l < "$PATTERNS")
if ((NPAT == 0)); then
  echo "check-secrets: WARNING: no forbidden patterns configured, internal-hostname check skipped" >&2
  echo "check-secrets:   (set CHECK_SECRETS_FORBIDDEN_PATTERNS or create ~/.config/agenthive/forbidden-patterns)" >&2
fi

# forbidden_hits <file>: prints the numbers of the patterns found in <file>.
forbidden_hits() {
  local i=0 p
  while IFS= read -r p; do
    i=$((i + 1))
    grep -qiF -- "$p" "$1" && echo "$i"
  done < "$PATTERNS"
  return 0
}

FINDINGS=0
finding() { echo "check-secrets: FOUND: $*"; FINDINGS=$((FINDINGS + 1)); }

GL=$(find_gitleaks)

if [[ $MODE == stdin ]]; then
  cat > "$TMP/input"
  if ! "$GL" stdin --config "$CONFIG" --redact --verbose --no-banner --log-level warn < "$TMP/input"; then
    finding "gitleaks reported a secret in the text (see above, values redacted)"
  fi
  for n in $(forbidden_hits "$TMP/input"); do
    finding "text matches forbidden pattern #$n"
  done
else
  git -C "$ROOT" rev-parse --verify --quiet "${RANGE%%..*}^{commit}" >/dev/null || die "unknown range start in $RANGE (git fetch first?)"
  mapfile -t COMMITS < <(git -C "$ROOT" rev-list "$RANGE")
  echo "check-secrets: ${#COMMITS[@]} commit(s) in $RANGE"
  if ((${#COMMITS[@]} > 0)); then
    if ! "$GL" git "$ROOT" --config "$CONFIG" --log-opts="$RANGE" --redact --verbose --no-banner --log-level warn; then
      finding "gitleaks reported a secret in $RANGE (see above, values redacted)"
    fi
    for c in "${COMMITS[@]}"; do
      short=${c:0:8}
      if ((SKIP_EMAIL == 0)); then
        allowed=" ${AGENTHIVE_ALLOWED_EMAILS:-} "
        for e in $(git -C "$ROOT" show -s --format='%ae %ce' "$c"); do
          # noreply@github.com is GitHub's own committer for merges made on github.com.
          [[ $e == *@users.noreply.github.com || $e == noreply@github.com || $allowed == *" $e "* ]] && continue
          finding "commit $short: author/committer email ${e:0:2}***@${e#*@} is not a GitHub noreply address"
        done
      fi
      if ((NPAT > 0)); then
        git -C "$ROOT" show -s --format='%an%n%cn%n%B' "$c" > "$TMP/meta"
        for n in $(forbidden_hits "$TMP/meta"); do
          finding "commit $short: message or author name matches forbidden pattern #$n"
        done
        while IFS= read -r path; do
          git -C "$ROOT" show --format= --no-color --unified=0 "$c" -- "$path" | grep '^+' | grep -v '^+++' > "$TMP/added" || true
          for n in $(forbidden_hits "$TMP/added"); do
            finding "commit $short: $path: added line matches forbidden pattern #$n"
          done
        done < <(git -C "$ROOT" show --format= --name-only --diff-filter=d "$c")
      fi
    done
  fi
fi

if ((FINDINGS > 0)); then
  echo "check-secrets: $FINDINGS finding(s). Don't push or post this; fix it first (see AGENTS.md, \"Working in a public repository\")." >&2
  exit 1
fi
echo "check-secrets: clean"
