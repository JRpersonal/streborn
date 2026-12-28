#!/bin/sh
# Prints our open winget-pkgs pull request for one package as
# "<number> <version> <days open>", or nothing when there is none.
#
#   winget-under-review.sh <package-id> [author]
#
# The release job submits a package only when this prints nothing. Until
# 2026-12-28 it sent every version and closed the older pull requests. Since
# 1.22 each version of the app needs a manual review that takes days, so every
# release put us back at the end of the queue and winget stayed on 1.21.0.
set -eu

pkg="$1"
author="${2:-JRpersonal}"
repo="${WINGET_REPO:-microsoft/winget-pkgs}"

# number<TAB>days<TAB>title, oldest first. A failing gh fails the script.
prs=$(gh pr list --repo "$repo" --author "$author" --state open --limit 100 \
  --json number,title,createdAt \
  --jq 'sort_by(.createdAt)[] | "\(.number)\t\((now - (.createdAt | fromdateiso8601)) / 86400 | floor)\t\(.title)"')

printf '%s\n' "$prs" | awk -F '\t' -v p=": $pkg version " \
  'index($3, p) { n = split($3, w, " "); print $1, w[n], $2; exit }'
