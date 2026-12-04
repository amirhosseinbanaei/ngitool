#!/bin/sh
# NgiTool installer — plain POSIX sh.
#
#   curl -fsSL https://raw.githubusercontent.com/amirhosseinbanaei/ngitool/main/install.sh | sh
#
# Environment:
#   NGITOOL_VERSION        install this release (vX.Y.Z) instead of the latest
#   NGITOOL_PREFIX         install into $NGITOOL_PREFIX/bin (default /usr/local)
#   NGITOOL_DOWNLOAD_BASE  mirror laid out as <base>/<tag>/<asset> (offline installs; https,
#                          or http only on 127.0.0.1/localhost)
#   NGITOOL_RELEASES_URL   JSON whose first "tag_name" is the release to install (same rule)
#   GITHUB_TOKEN           sent to api.github.com only, for its rate limit
#
# Flags:
#   --uninstall            remove the binary and the ngt alias
#
# Everything runs from main, called on the last line: a download cut short
# by the network defines functions only and runs nothing.
set -eu

REPO=amirhosseinbanaei/ngitool

if [ -t 1 ] && [ -z "${NO_COLOR+x}" ] && [ "${TERM:-dumb}" != dumb ]; then
	BOLD=$(printf '\033[1m') DIM=$(printf '\033[90m') GREEN=$(printf '\033[32m')
	RED=$(printf '\033[31m') YELLOW=$(printf '\033[33m') CYAN=$(printf '\033[36m') RESET=$(printf '\033[0m')
else
	BOLD='' DIM='' GREEN='' RED='' YELLOW='' CYAN='' RESET=''
fi

say() { printf '%s\n' "$*"; }
step() { printf '%s•%s %s\n' "$CYAN" "$RESET" "$*"; }
ok() { printf '%s✔%s %s\n' "$GREEN" "$RESET" "$*"; }
warn() { printf '%s!%s %s\n' "$YELLOW" "$RESET" "$*"; }
die() {
	printf '%s✖%s %s\n' "$RED" "$RESET" "$*" >&2
	exit 1
}

# Non-root needs a prefix it can write (or create).
check_prefix() {
	[ "$(id -u)" -eq 0 ] && return 0
	d=$BIN_DIR
	while [ ! -d "$d" ]; do d=$(dirname "$d"); done
	[ -w "$d" ] || die "cannot write to $BIN_DIR — run as root (curl … | sudo sh) or set NGITOOL_PREFIX to a directory you own, e.g. NGITOOL_PREFIX=\$HOME/.local"
}

# is_loopback URL: plain http is accepted only for a mirror on this machine.
is_loopback() {
	case $1 in
	http://127.0.0.1/* | http://127.0.0.1:* | http://localhost/* | http://localhost:* | http://\[::1\]*) return 0 ;;
	esac
	return 1
}

# check_url URL NAME: https, or http on loopback (the offline test mirror).
check_url() {
	case $1 in
	https://*) return 0 ;;
	esac
	is_loopback "$1" && return 0
	die "$2 must be an https URL (plain http only for 127.0.0.1/localhost): $1"
}

# fetch URL FILE
fetch() {
	auth=''
	case $1 in https://api.github.com/*) [ -n "${GITHUB_TOKEN:-}" ] && auth="Authorization: Bearer $GITHUB_TOKEN" ;; esac
	if [ "$FETCH" = curl ]; then
		# https only, redirects included; the loopback mirror is plain http.
		proto="--proto =https --proto-redir =https --tlsv1.2"
		is_loopback "$1" && proto="--proto =http --proto-redir =http"
		# shellcheck disable=SC2086
		if [ -n "$auth" ]; then curl -fsSL $proto -H "$auth" -o "$2" "$1"; else curl -fsSL $proto -o "$2" "$1"; fi
	else
		https_only=--https-only
		is_loopback "$1" && https_only=''
		# shellcheck disable=SC2086
		if [ -n "$auth" ]; then wget -q $https_only --header="$auth" -O "$2" "$1"; else wget -q $https_only -O "$2" "$1"; fi
	fi
}

# valid_tag TAG: vMAJOR.MINOR.PATCH with an optional -prerelease part, so a
# tampered releases answer cannot steer paths or URLs.
valid_tag() {
	printf '%s\n' "$1" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'
}

uninstall() {
	check_prefix
	removed=0
	for f in "$BIN_DIR/ngitool" "$BIN_DIR/ngitool.prev"; do
		if [ -e "$f" ]; then rm -f "$f" && ok "Removed $f" && removed=1; fi
	done
	if [ -L "$BIN_DIR/ngt" ] && [ "$(readlink "$BIN_DIR/ngt")" = ngitool ]; then
		rm -f "$BIN_DIR/ngt" && ok "Removed $BIN_DIR/ngt" && removed=1
	fi
	[ "$removed" -eq 1 ] || say "Nothing to remove in $BIN_DIR"
	say "${DIM}Config and state stay in /etc/ngitool, /var/lib/ngitool and /var/cache/ngitool — delete them by hand if you want them gone.${RESET}"
}

main() {
	BASE=${NGITOOL_DOWNLOAD_BASE:-https://github.com/$REPO/releases/download}
	BASE=${BASE%/}
	RELEASES=${NGITOOL_RELEASES_URL:-https://api.github.com/repos/$REPO/releases/latest}
	PREFIX=${NGITOOL_PREFIX:-/usr/local}
	BIN_DIR=$PREFIX/bin

	if [ "${1:-}" = "--uninstall" ]; then
		uninstall
		exit 0
	elif [ $# -gt 0 ]; then
		die "unknown argument: $1 (the only flag is --uninstall)"
	fi

	[ "$(uname -s)" = Linux ] || die "NgiTool runs on Linux only (this is $(uname -s))"
	case $(uname -m) in
	x86_64 | amd64) ARCH=amd64 ;;
	aarch64 | arm64) ARCH=arm64 ;;
	armv7* | armv8l) ARCH=armv7 ;;
	*) die "no NgiTool build for $(uname -m) — releases exist for amd64, arm64 and armv7" ;;
	esac

	if command -v curl >/dev/null 2>&1; then
		FETCH=curl
	elif command -v wget >/dev/null 2>&1; then
		FETCH=wget
	else
		die "needs curl or wget to download — install one of them (apt install curl)"
	fi

	if command -v sha256sum >/dev/null 2>&1; then
		sha256() { sha256sum "$1" | cut -d' ' -f1; }
	elif command -v shasum >/dev/null 2>&1; then
		sha256() { shasum -a 256 "$1" | cut -d' ' -f1; }
	else
		die "needs sha256sum or shasum to verify the download (apt install coreutils)"
	fi

	check_url "$BASE" NGITOOL_DOWNLOAD_BASE
	check_url "$RELEASES" NGITOOL_RELEASES_URL
	check_prefix

	TMP=$(mktemp -d)
	# Clean up on every exit; on Ctrl-C or TERM also stop (a bare cleanup
	# trap would let the script carry on after the signal).
	trap 'rm -rf "$TMP"' EXIT
	trap 'rm -rf "$TMP"; exit 130' INT
	trap 'rm -rf "$TMP"; exit 143' TERM

	if [ -n "${NGITOOL_VERSION:-}" ]; then
		TAG=v${NGITOOL_VERSION#v}
	else
		step "Finding the latest release"
		fetch "$RELEASES" "$TMP/release.json" ||
			die "cannot read $RELEASES — offline or rate-limited? set NGITOOL_VERSION=vX.Y.Z (and NGITOOL_DOWNLOAD_BASE for a mirror)"
		TAG=$(tr ',' '\n' <"$TMP/release.json" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)
		[ -n "$TAG" ] || die "no release found at $RELEASES — set NGITOOL_VERSION=vX.Y.Z"
	fi
	valid_tag "$TAG" || die "\"$TAG\" is not a release tag (vX.Y.Z or vX.Y.Z-pre)"

	ASSET=ngitool_${TAG#v}_linux_${ARCH}.tar.gz
	step "Downloading $ASSET ($TAG)"
	fetch "$BASE/$TAG/checksums.txt" "$TMP/checksums.txt" || die "cannot download $BASE/$TAG/checksums.txt"
	fetch "$BASE/$TAG/$ASSET" "$TMP/$ASSET" || die "cannot download $BASE/$TAG/$ASSET"

	WANT=$(awk -v a="$ASSET" '$2 == a || $2 == "*" a { print $1; exit }' "$TMP/checksums.txt")
	[ -n "$WANT" ] || die "$ASSET is not listed in checksums.txt — refusing to install an unverified binary"
	GOT=$(sha256 "$TMP/$ASSET")
	[ "$WANT" = "$GOT" ] || die "checksum mismatch for $ASSET (expected $WANT, got $GOT) — the download is corrupt or was tampered with; nothing was installed"
	ok "Verified SHA-256"

	tar -xzf "$TMP/$ASSET" -C "$TMP" ngitool || die "$ASSET has no ngitool binary"
	chmod 755 "$TMP/ngitool"

	# Run the new binary before it replaces anything: one that does not run
	# here is never installed.
	INSTALLED=$(NGITOOL_NO_UPDATE_CHECK=1 "$TMP/ngitool" version --json 2>/dev/null |
		sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p') || true
	[ -n "$INSTALLED" ] || die "$ASSET does not run on this machine — nothing was installed"

	mkdir -p "$BIN_DIR"
	# Keep the current binary as ngitool.prev (what `ngitool update --rollback`
	# swaps back), then write next to the target and rename over it: a
	# running ngitool keeps working.
	if [ -f "$BIN_DIR/ngitool" ] && [ ! -L "$BIN_DIR/ngitool" ]; then
		cp -p "$BIN_DIR/ngitool" "$BIN_DIR/.ngitool.prev.$$"
		mv -f "$BIN_DIR/.ngitool.prev.$$" "$BIN_DIR/ngitool.prev"
	fi
	cp "$TMP/ngitool" "$BIN_DIR/.ngitool.new.$$"
	chmod 755 "$BIN_DIR/.ngitool.new.$$"
	mv -f "$BIN_DIR/.ngitool.new.$$" "$BIN_DIR/ngitool"

	# The alias: created when free, left alone when it is someone else's.
	if [ ! -e "$BIN_DIR/ngt" ] && [ ! -L "$BIN_DIR/ngt" ]; then
		ln -s ngitool "$BIN_DIR/ngt"
	elif [ -L "$BIN_DIR/ngt" ] && [ "$(readlink "$BIN_DIR/ngt")" = ngitool ]; then
		:
	else
		warn "$BIN_DIR/ngt exists and is not NgiTool's alias — left as it is"
	fi

	say ""
	ok "${BOLD}NgiTool $INSTALLED${RESET} installed"
	say "    ${DIM}binary${RESET}  $BIN_DIR/ngitool"
	[ -f "$BIN_DIR/ngitool.prev" ] && say "    ${DIM}prev  ${RESET}  $BIN_DIR/ngitool.prev"
	say "    ${DIM}alias ${RESET}  $BIN_DIR/ngt"
	case ":$PATH:" in
	*":$BIN_DIR:"*) ;;
	*) warn "$BIN_DIR is not on your PATH — add it: export PATH=\"$BIN_DIR:\$PATH\"" ;;
	esac
	say ""
	say "  Next: ${BOLD}ngitool doctor${RESET}"
}

main "$@"
