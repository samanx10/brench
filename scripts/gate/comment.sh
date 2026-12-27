#!/usr/bin/env bash
# Post or update the brench gate comment on a pull request.
#
# Finds the previous comment by the hidden marker on its first line
# (<!-- brench-gate -->) and edits it in place, so a PR gets one comment that
# tracks the latest push instead of one comment per push.
#
# Env: GH_TOKEN (or GITHUB_TOKEN), GITHUB_REPOSITORY (owner/repo), PR_NUMBER,
#      BODY_FILE (Markdown written by `brench gate --md`), MARKER (hidden
#      first line that finds the comment again; default <!-- brench-gate -->),
#      COMMENT_AUTHOR (login that owns the comment; default github-actions[bot],
#      set it when GH_TOKEN is a personal or app token). Needs the gh CLI.
# Exits 0 on success; non-zero if gh fails (the action treats that as a warning).
set -euo pipefail

marker="${MARKER:-<!-- brench-gate -->}"
: "${GITHUB_REPOSITORY:?}" "${PR_NUMBER:?}" "${BODY_FILE:?}"
export GH_TOKEN="${GH_TOKEN:-${GITHUB_TOKEN:-}}"
author="${COMMENT_AUTHOR:-github-actions[bot]}"

if ! grep -qF "$marker" < <(head -n 1 "$BODY_FILE"); then
  # Keep the marker even if the body came from somewhere else.
  tmp=$(mktemp)
  { echo "$marker"; cat "$BODY_FILE"; } >"$tmp"
  BODY_FILE=$tmp
fi

# First comment by $author whose body starts with the marker (oldest first).
# Filtering on the author means nobody else can make the bot edit their comment.
ids=$(gh api --paginate "repos/${GITHUB_REPOSITORY}/issues/${PR_NUMBER}/comments?per_page=100" \
  --jq ".[] | select(.user.login == \"${author}\" and (.body | startswith(\"${marker}\"))) | .id")
id=$(printf '%s\n' "$ids" | awk 'NF { print; exit }')

if [ -n "$id" ]; then
  gh api --method PATCH "repos/${GITHUB_REPOSITORY}/issues/comments/${id}" -F "body=@${BODY_FILE}" >/dev/null
  echo "updated comment ${id}"
else
  gh api --method POST "repos/${GITHUB_REPOSITORY}/issues/${PR_NUMBER}/comments" -F "body=@${BODY_FILE}" >/dev/null
  echo "created comment"
fi
