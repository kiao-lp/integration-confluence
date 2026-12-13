#!/bin/sh
set -eu
repo=$1
name=managed-confluence
apm=$2
trial=$(mktemp -d /tmp/kiao-a-apm-XXXXXXXX)
trap 'rm -rf -- "$trial"' EXIT
mkdir -p "$trial/$name" "$trial/consumer"
git -C "$repo" archive HEAD | tar -xf - -C "$trial/$name"
cd "$trial/consumer"
git init -q
cat > apm.yml <<YAML
name: lot-a-consumer
version: 0.1.0
targets: [codex, claude]
dependencies:
  apm:
    - path: ../$name
YAML
"$apm" install
"$apm" install --frozen
for dest in .agents .claude; do
    for file in SKILL.md agents/openai.yaml scripts/appel.sh scripts/bytes.py references/operations.md; do
        cmp "$trial/$name/$file" "$dest/skills/$name/$file"
    done
    for example in "$trial/$name"/examples/*.json; do
        cmp "$example" "$dest/skills/$name/examples/${example##*/}"
    done
    printf '%s\n' "Installation indépendante vérifiée $dest/skills/$name"
done
