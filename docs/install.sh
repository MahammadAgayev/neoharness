#!/bin/sh
# Installs the latest neoharness release to $BIN (default ~/.local/bin):
#   curl -fsSL https://mahammadagayev.github.io/neoharness/install.sh | sh
# Set VERSION to a tag, such as v0.1.1, for another release.
set -eu

fail() {
	echo "neoharness: $*" >&2
	exit 1
}

# A function, so that a download cut short runs nothing.
main() {
	bin=${BIN:-$HOME/.local/bin}
	releases=https://github.com/MahammadAgayev/neoharness/releases
	url=$releases/latest/download
	[ -z "${VERSION:-}" ] || url=$releases/download/$VERSION

	case $(uname -s) in
	Darwin) os=darwin ;;
	Linux) os=linux ;;
	*) fail "no release for $(uname -s); on Windows use install.ps1" ;;
	esac
	case $(uname -m) in
	arm64 | aarch64) arch=arm64 ;;
	x86_64 | amd64) arch=amd64 ;;
	*) fail "no release for $(uname -m)" ;;
	esac

	mkdir -p "$bin"
	# Inside $bin, so that the last mv is atomic and works while neoharness runs.
	tmp=$(mktemp -d "$bin/.neoharness.XXXXXX")
	trap 'rm -rf "$tmp"' EXIT
	trap 'exit 1' HUP INT TERM

	curl -fsSL "$url/checksums.txt" -o "$tmp/checksums.txt" || fail "cannot download $url/checksums.txt"
	grep -- "-$os-$arch\.tar\.gz\$" "$tmp/checksums.txt" >"$tmp/sum" || fail "the release has no $os-$arch build"
	file=$(awk '{ print $2 }' "$tmp/sum")
	name=${file%.tar.gz}

	echo "downloading $name"
	curl -fsSL "$url/$file" -o "$tmp/$file" || fail "cannot download $url/$file"
	if command -v sha256sum >/dev/null; then
		check=sha256sum
	else
		check="shasum -a 256"
	fi
	(cd "$tmp" && $check -c sum >/dev/null) || fail "the checksum of $file does not match"
	tar -xzf "$tmp/$file" -C "$tmp"
	mv -f "$tmp/$name/neoharness" "$bin/neoharness"
	echo "installed $bin/neoharness"

	if ! command -v claude >/dev/null; then
		if command -v opencode >/dev/null; then
			echo
			echo "Claude Code is the default agent. To use OpenCode, run:"
			echo "  mkdir -p ~/.neoharness && echo 'require(\"neoharness\").setup({ sessions = \"opencode\" })' >> ~/.neoharness/init.lua"
		else
			echo
			echo "neoharness runs Claude Code or OpenCode. Install one of them first:"
			echo "  https://code.claude.com/docs/en/setup or https://opencode.ai"
		fi
	fi

	echo
	case :$PATH: in
	*:"$bin":*) echo "Run neoharness from a project folder." ;;
	*)
		echo "$bin is not on your PATH. Add this line to your shell's startup file:"
		echo "  export PATH=\"$bin:\$PATH\""
		echo "Then run neoharness from a project folder."
		;;
	esac
}

main
