#!/usr/bin/env sh
# Generate shell completion scripts using Cobra's built-in `completion` command.
# Invoked by GoReleaser (before.hooks) so the scripts can be bundled into
# archives and OS packages.
set -e

rm -rf completions
mkdir completions

for sh in bash zsh fish; do
	go run . completion "$sh" >"completions/dockreaper.$sh"
done
