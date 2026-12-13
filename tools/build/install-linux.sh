#!/bin/sh
set -eu

source_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
data_dir=${XDG_DATA_HOME:-"$HOME/.local/share"}
case "$data_dir" in
  /*) ;;
  *) printf '%s\n' 'XDG_DATA_HOME must be an absolute path.' >&2; exit 1 ;;
esac
case "$data_dir" in
  *'
'*|*"$(printf '\r')"*) printf '%s\n' 'The install path must fit on one desktop-entry line.' >&2; exit 1 ;;
esac

install -d -m 0755 "$data_dir" "$data_dir/applications"
stage=$(mktemp -d "$data_dir/.wingsh-install.XXXXXX")
previous="$stage.previous"
target="$data_dir/wingsh"
trap 'rm -rf -- "$stage"' EXIT
trap 'exit 1' HUP INT TERM

for name in wingsh-desktop wingsh wingsh-privacy-worker; do
  install -m 0755 "$source_dir/$name" "$stage/$name"
done
install -m 0644 "$source_dir/wingsh.png" "$stage/wingsh.png"
install -m 0644 "$source_dir/THIRD_PARTY_NOTICES.txt" "$stage/THIRD_PARTY_NOTICES.txt"

if [ -e "$target" ] || [ -L "$target" ]; then
  mv -- "$target" "$previous"
fi
if ! mv -- "$stage" "$target"; then
  if [ -e "$previous" ] || [ -L "$previous" ]; then
    mv -- "$previous" "$target"
  fi
  exit 1
fi

# Desktop Entry Exec first unescapes string values, then quoted arguments.
exec_path=$(printf '%s' "$target/wingsh-desktop" | sed 's/\\/\\\\\\\\/g; s/"/\\\\"/g; s/`/\\\\`/g; s/\$/\\\\$/g; s/%/%%/g')
icon_path=$(printf '%s' "$target/wingsh.png" | sed 's/\\/\\\\/g')
desktop=$(mktemp "$data_dir/applications/.wingsh.XXXXXX")
trap 'rm -rf -- "$stage"; rm -f -- "$desktop"' EXIT
printf '[Desktop Entry]\nType=Application\nName=WingSH\nComment=AI remote operations\nExec="%s"\nIcon=%s\nTerminal=false\nCategories=Development;System;\n' "$exec_path" "$icon_path" > "$desktop"
chmod 0644 "$desktop"
mv -- "$desktop" "$data_dir/applications/io.wingsh.desktop.desktop"
if [ -e "$previous" ] || [ -L "$previous" ]; then
  rm -rf -- "$previous"
fi
printf 'WingSH installed: %s\nOpen WingSH from your application menu. Install the CLI and AI skill in Settings.\n' "$target"
