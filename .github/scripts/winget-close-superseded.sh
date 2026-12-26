#!/bin/sh
# Closes our own open winget-pkgs pull requests for versions older than the
# one just submitted. The moderators review by hand and slowly, so without this
# every release adds two more pull requests to the pile (ten on 2026-12-26) and
# an old version can still be merged after a newer one was sent.
#
#   winget-close-superseded.sh <version> [author]     GH_TOKEN closes them
#
# Nothing is closed for a package whose new version has no open pull request.
set -eu

ver="$1"
author="${2:-JRpersonal}"
repo="${WINGET_REPO:-microsoft/winget-pkgs}"

# number<TAB>title, one line per open pull request
prs=$(gh pr list --repo "$repo" --author "$author" --state open --limit 100 \
  --json number,title --jq '.[] | "\(.number)\t\(.title)"')

for pkg in JRpersonal.STReborn JRpersonal.strctl; do
  new=$(printf '%s\n' "$prs" | awk -F '\t' -v t=": $pkg version $ver" 'substr($2, length($2) - length(t) + 1) == t { print $1; exit }')
  if [ -z "$new" ]; then
    echo "$pkg $ver has no open pull request, the older ones stay"
    continue
  fi
  printf '%s\n' "$prs" | awk -F '\t' -v p=": $pkg version " 'index($2, p) { n = split($2, w, " "); print $1, w[n] }' |
    while read -r num old; do
      [ "$old" != "$ver" ] || continue
      # Only what sorts below the new version.
      low=$(printf '%s\n%s\n' "$old" "$ver" | sort -V | head -1)
      [ "$low" = "$old" ] || continue
      echo "closing #$num ($pkg $old), superseded by #$new"
      gh pr close "$num" --repo "$repo" --comment "Superseded by #$new ($ver)." </dev/null
    done
done
