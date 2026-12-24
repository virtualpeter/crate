#!/usr/bin/env bash
# Submit a signed .pkg to Apple's notary service and staple the ticket.
# Args: <pkg> <notarytool-keychain-profile>
#
# Stapling matters more than the submission: the ticket travels with the file,
# so a Mac with no network still sees a notarized installer.
#
# Create the profile once:
#   xcrun notarytool store-credentials <profile> --apple-id … --team-id …
#
# CRATE_NOTARY_WAIT bounds the wait (default 30m). Apple's queue is
# unpredictable, so the wait is capped and the run is resumable with
# 'make staple' rather than being lost when someone gives up on a blocked
# terminal.
set -euo pipefail

target="${1:?pkg to notarize}"
profile="${2:?notarytool keychain profile}"

test "$(uname -s)" = Darwin || { echo "notarize: macOS only" >&2; exit 1; }
test -e "$target" || { echo "notarize: missing $target" >&2; exit 1; }
xcrun notarytool --help >/dev/null 2>&1 || { echo "notarize: notarytool not available (install Xcode)" >&2; exit 1; }

case "$target" in
*.pkg)
	if ! pkgutil --check-signature "$target" >/dev/null 2>&1; then
		echo "notarize: $target is not signed; run make signed-package first" >&2
		exit 1
	fi
	;;
*)
	echo "notarize: expected a .pkg, got $target" >&2
	exit 1
	;;
esac

work="$(mktemp -d /tmp/crate-notarize.XXXXXX)"
cleanup() { rm -rf "$work"; }
trap cleanup EXIT

echo "Notarizing $(basename "$target")..."
wait_for="${CRATE_NOTARY_WAIT:-30m}"
log="$work/submit.log"
xcrun notarytool submit "$target" \
	--keychain-profile "$profile" --wait --timeout "$wait_for" 2>&1 | tee "$log" || true

# Judge the outcome by what the service said, not by notarytool's exit code:
# a timeout and a rejection are different problems with different fixes.
id="$(sed -nE 's/^ *id: ([0-9a-f-]{36}).*/\1/p' "$log" | head -1)"
if grep -q 'status: Invalid' "$log"; then
	echo >&2
	echo "notarize: Apple rejected $(basename "$target")" >&2
	if [[ -n "$id" ]]; then
		echo "notarize: reasons follow (submission $id)" >&2
		xcrun notarytool log "$id" --keychain-profile "$profile" >&2 || true
	fi
	exit 1
fi
if ! grep -q 'status: Accepted' "$log"; then
	echo >&2
	echo "notarize: stopped waiting after $wait_for; Apple is still processing $(basename "$target")" >&2
	test -n "$id" && echo "notarize: submission $id" >&2
	echo "notarize: check with  xcrun notarytool history --keychain-profile $profile" >&2
	echo "notarize: finish with  make staple  — do not rebuild first, that invalidates the ticket" >&2
	echo "notarize: set CRATE_NOTARY_WAIT (e.g. 2h) to wait longer next time" >&2
	exit 1
fi

xcrun stapler staple "$target"
xcrun stapler validate "$target"
spctl -a -vvv -t install "$target"

echo "Notarized and stapled: $target"
