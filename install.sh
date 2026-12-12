#!/bin/sh
# Install or update tether into a folder of the current project (default
# ./tether). macOS and Linux. Usage, from your project root:
#
#   curl -fsSL https://raw.githubusercontent.com/mrmacsi/any-loop/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/mrmacsi/any-loop/main/install.sh | sh -s -- my-folder
#
# Updating keeps your channel, tasks, logs and settings; only the program and
# docs are replaced.
set -eu

DIR="${1:-tether}"
REPO="mrmacsi/any-loop"

case "$(uname -s)" in
  Darwin) OS=darwin ;;
  Linux) OS=linux ;;
  *) echo "Unsupported OS: $(uname -s). On Windows use install.ps1." >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  arm64|aarch64) ARCH=arm64 ;;
  *) echo "Unsupported CPU: $(uname -m)" >&2; exit 1 ;;
esac

URL="${TETHER_INSTALL_URL:-https://github.com/$REPO/releases/latest/download/tether_${OS}_${ARCH}.tar.gz}"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

ASSET="tether_${OS}_${ARCH}.tar.gz"
echo "Downloading $URL"
if command -v curl >/dev/null 2>&1 && curl -fsSL "$URL" -o "$TMP/$ASSET" 2>/dev/null; then
  :
elif command -v wget >/dev/null 2>&1 && wget -q "$URL" -O "$TMP/$ASSET" 2>/dev/null; then
  :
elif command -v gh >/dev/null 2>&1 && gh release download --repo "$REPO" --pattern "$ASSET" --dir "$TMP" --clobber; then
  # Direct download failed (network, proxy): try the GitHub CLI.
  :
else
  echo "Download failed. Check your connection, or download the archive from https://github.com/mrmacsi/any-loop/releases." >&2
  exit 1
fi
mv "$TMP/$ASSET" "$TMP/tether.tar.gz"
tar -xzf "$TMP/tether.tar.gz" -C "$TMP"

if [ -x "$DIR/tether" ]; then
  echo "Updating $DIR (stopping its listener first)"
  "$DIR/tether" system:stop >/dev/null 2>&1 || true
  UPDATED=1
else
  UPDATED=0
fi
mkdir -p "$DIR"
# Program and docs only: tether.json, runtime/, logs/ and inbox/ stay as they are.
cp "$TMP/tether/tether" "$DIR/tether.new" && mv "$DIR/tether.new" "$DIR/tether"
chmod +x "$DIR/tether"
rm -rf "$DIR/docs"
cp -R "$TMP/tether/docs" "$DIR/docs"
for f in README.md .env.example .gitignore; do
  cp "$TMP/tether/$f" "$DIR/$f"
done

# A 'tether' command on your PATH: typed in any project folder it runs that
# project's tether, so there is no tether/tether to type.
BIN="$HOME/.local/bin"
mkdir -p "$BIN"
cp "$TMP/tether/tether" "$BIN/tether.new" && chmod +x "$BIN/tether.new" && mv "$BIN/tether.new" "$BIN/tether"
case ":$PATH:" in
  *":$BIN:"*) ON_PATH=1 ;;
  *) ON_PATH=0 ;;
esac
if [ "$ON_PATH" = 0 ]; then
  case "$(basename "${SHELL:-sh}")" in
    zsh) RC="$HOME/.zshrc" ;;
    bash) if [ "$(uname -s)" = Darwin ]; then RC="$HOME/.bash_profile"; else RC="$HOME/.bashrc"; fi ;;
    *) RC="$HOME/.profile" ;;
  esac
  LINE='export PATH="$HOME/.local/bin:$PATH"'
  if ! grep -qsF "$LINE" "$RC"; then
    printf '\n# tether\n%s\n' "$LINE" >> "$RC"
    echo "Added ~/.local/bin to your PATH in $RC."
  fi
fi

echo
"$DIR/tether" version
if [ "$UPDATED" = 1 ]; then
  echo "Updated. Start the listener again: tether system:start"
else
  echo "Installed into ./$DIR. Next:"
  echo "  1. Create .env here in the project root with TELEGRAM_BOT_TOKEN and TELEGRAM_CHAT_ID (template: $DIR/.env.example)"
  echo "  2. tether system:start"
  echo "  3. Tell your agent: Read $DIR/docs/boot.coder.md and do exactly what it says."
fi
echo "From now on just type tether in this folder (e.g. tether update)."
if [ "$ON_PATH" = 0 ]; then
  echo "Open a new terminal first (or run: export PATH=\"\$HOME/.local/bin:\$PATH\")."
fi
