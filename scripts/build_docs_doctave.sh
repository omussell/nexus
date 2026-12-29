#!/bin/sh
set -e

# doctave serves a dir's README.md at "/" and drops index.md (they collide),
# so build from a temp copy with index.md renamed; sources stay mkdocs-compatible.
build_site() {
  src_docs=$1
  yaml=$2
  target=$3
  tmp=$(mktemp -d)
  cp -R "$src_docs" "$tmp/docs"
  mv "$tmp/docs/index.md" "$tmp/docs/README.md"
  base=$(basename "$src_docs")
  sed -e "s|path: $base/|path: docs/|" -e 's|index\.md|README.md|' -e 's|^docs_dir: .*$|docs_dir: docs|' "$yaml" > "$tmp/doctave.yaml"
  (cd "$tmp" && doctave build)
  rm -rf "$target"
  mkdir -p "$target"
  cp -R "$tmp/site/." "$target/"
  rm -rf "$tmp"
}

root_target=$(mktemp -d)
build_site documentation doctave.yaml "$root_target"

rm -rf docs
mkdir -p docs
cp -R "$root_target/." docs/
rm -rf "$root_target"
sed 's|https://omussell\.github\.io/nexus/|./|g' docs/index.html > docs/index.html.tmp && mv docs/index.html.tmp docs/index.html

for sys in croid nauvis fulgora vulcanus gleba aquilo nexus pomus pid; do
  build_site "systems/$sys/docs" "systems/$sys/doctave.yaml" "docs/systems/$sys"
done

# doctave emits absolute, site-root URLs; on a flat host they escape the
# subdirectory (assets, nav pages, home). Make internal URLs relative.
find docs -name '*.html' | while read -r f; do
  sed -e 's|="/assets/|="assets/|g' \
      -e 's|href="/"|href="."|g' \
      -e 's|href="/\([a-z0-9-]*\.html\)"|href="\1"|g' \
      -e 's|href="/\([a-z0-9-]*\)"|href="\1.html"|g' \
      "$f" > "$f.tmp" && mv "$f.tmp" "$f"
done