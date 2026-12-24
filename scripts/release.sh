#!/usr/bin/env bash
# Create a GitHub release for the notarized crate pkg and Linux binary.
# Args: <tag> <pkg> [linux-binary]
#
# HEAD must already be tagged <tag>, the working tree must be clean, and the
# pkg must carry a stapled notarization ticket.
#
# Env:
#   REPO     owner/name (default: GitHub remote named origin)
#   TITLE    release title (default the tag)
#   DRAFT=1  create a draft release
#   DRY_RUN=1 print the gh command; do not create the release
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

tag="${1:?tag (e.g. v1.2.3)}"
pkg="${2:?notarized pkg}"
linux="${3:-}"
title="${TITLE:-$tag}"
repo="${REPO:-}"

if [ -n "$(git status --porcelain)" ]; then
	echo "make release: working tree is dirty; commit or stash first" >&2
	git status --porcelain >&2
	exit 1
fi

head="$(git describe --tags --exact-match 2>/dev/null || true)"
if [ -z "$head" ]; then
	echo "make release: HEAD is not an exact git tag (want vX.X.X)" >&2
	exit 1
fi
if [ "$tag" != "$head" ]; then
	echo "make release: tag \"$tag\" does not match HEAD \"$head\"" >&2
	exit 1
fi
case "$tag" in
v[0-9]*.[0-9]*.[0-9]*)
	if ! printf '%s\n' "$tag" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$'; then
		echo "make release: HEAD tag \"$tag\" is not vX.X.X" >&2
		exit 1
	fi
	;;
*)
	echo "make release: HEAD tag \"$tag\" is not vX.X.X" >&2
	exit 1
	;;
esac

test -f "$pkg" || { echo "make release: missing $pkg" >&2; exit 1; }
if [ -n "$linux" ]; then
	test -f "$linux" || { echo "make release: missing $linux" >&2; exit 1; }
	test -x "$linux" || { echo "make release: $linux is not executable" >&2; exit 1; }
fi
command -v xcrun >/dev/null || { echo "make release: xcrun is not on PATH (need stapler to verify the pkg)" >&2; exit 1; }
if ! xcrun stapler validate "$pkg"; then
	echo "make release: $pkg is not notarized (run make notarize, or make staple if the wait was interrupted)" >&2
	exit 1
fi

command -v gh >/dev/null || { echo "make release: gh is not on PATH" >&2; exit 1; }

github_repo_from_url() {
	local s="$1"
	s="${s%.git}"
	s="${s%/}"
	local path=""
	case "$s" in
	git@github.com:*) path="${s#git@github.com:}" ;;
	ssh://git@github.com/*) path="${s#ssh://git@github.com/}" ;;
	https://github.com/*) path="${s#https://github.com/}" ;;
	http://github.com/*) path="${s#http://github.com/}" ;;
	*) return 1 ;;
	esac
	path="${path#/}"
	local owner="${path%%/*}"
	local rest="${path#*/}"
	local name="${rest%%/*}"
	if [ -z "$owner" ] || [ -z "$name" ] || [ "$owner" = "$path" ]; then
		return 1
	fi
	printf '%s/%s\n' "$owner" "$name"
}

if [ -z "$repo" ]; then
	url="$(git remote get-url origin 2>/dev/null || true)"
	if [ -n "$url" ]; then
		repo="$(github_repo_from_url "$url" || true)"
	fi
fi
if [ -z "$repo" ]; then
	echo "make release: no GitHub remote named origin; set REPO=owner/name" >&2
	exit 1
fi
case "$repo" in
*/*) ;;
*)
	echo "make release: REPO must be owner/name (got \"$repo\")" >&2
	exit 1
	;;
esac

echo "GitHub release $tag on $repo"
echo "  title: $title"
if [ "${DRAFT:-}" = 1 ] || [ "${DRAFT:-}" = true ]; then
	echo "  draft: yes"
fi
echo "  $pkg"
assets=("$pkg")
if [ -n "$linux" ]; then
	echo "  $linux"
	assets+=("$linux")
fi

gh_args=(release create "$tag" --repo "$repo" --title "$title" --generate-notes --verify-tag "${assets[@]}")
if [ "${DRAFT:-}" = 1 ] || [ "${DRAFT:-}" = true ]; then
	gh_args+=(--draft)
fi

if [ "${DRY_RUN:-}" = 1 ] || [ "${DRY_RUN:-}" = true ]; then
	echo "make release: dry run (not creating the release)"
	printf '  gh'
	for a in "${gh_args[@]}"; do
		printf ' %q' "$a"
	done
	printf '\n'
	exit 0
fi

gh "${gh_args[@]}"
