#!/usr/bin/env bash
# Posts the report as a PR comment. Comments are found by the marker the
# report starts with. BEHAVIOR, like Infracost's:
#   update          edit the first marked comment, or post one (default)
#   new             always post a new comment
#   delete-and-new  delete every marked comment, then post
#   hide-and-new    minimize every marked comment as outdated, then post
set -euo pipefail

marker="<!-- pipetest-diff -->"
behavior="${BEHAVIOR:-update}"
case "$behavior" in
  update | new | delete-and-new | hide-and-new) ;;
  *) echo "::error::behavior $behavior: want update, new, delete-and-new or hide-and-new" >&2; exit 2 ;;
esac

existing=()
if [[ "$behavior" != "new" ]]; then
  mapfile -t existing < <(gh api --paginate "repos/$REPO/issues/$PR/comments" \
    --jq ".[] | select(.body | startswith(\"$marker\")) | \"\(.id) \(.node_id)\"")
fi

post() {
  gh api --method POST "repos/$REPO/issues/$PR/comments" -F body=@"$REPORT" >/dev/null
  echo "posted a comment"
}

case "$behavior" in
  update)
    if [[ ${#existing[@]} -gt 0 ]]; then
      id="${existing[0]%% *}"
      gh api --method PATCH "repos/$REPO/issues/comments/$id" -F body=@"$REPORT" >/dev/null
      echo "updated comment $id"
    else
      post
    fi
    ;;
  new) post ;;
  delete-and-new)
    for c in "${existing[@]}"; do
      gh api --method DELETE "repos/$REPO/issues/comments/${c%% *}" >/dev/null
      echo "deleted comment ${c%% *}"
    done
    post
    ;;
  hide-and-new)
    for c in "${existing[@]}"; do
      gh api graphql -f query='mutation($id: ID!) { minimizeComment(input: {subjectId: $id, classifier: OUTDATED}) { clientMutationId } }' \
        -f id="${c#* }" >/dev/null
      echo "hid comment ${c%% *}"
    done
    post
    ;;
esac
