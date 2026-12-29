#!/usr/bin/env bash
# Hook of the fix-cves skill: stops the commands that would push an image.
# It reads the text of the command, so it can't see what a program does inside.
input=$(cat)
command=$(jq -r '.tool_input.command // empty' <<<"$input" 2>/dev/null) || command=$input
command=${command//\\$'\n'/ } # join the lines that end with a backslash

end='([^[:alnum:]_-]|$)'
builder='(^|[^[:alnum:]_-])(docker|docker-compose|podman|podman-compose|nerdctl|buildah|depot|buildctl)[[:space:]]'
copier='(^|[^[:alnum:]_-])(crane|skopeo|oras|regctl)[[:space:]]'
okteto='(^|[^[:alnum:]_-])okteto([[:space:]]+-[^[:space:]]+([[:space:]]+[^-[:space:]][^[:space:]]*)?)*[[:space:]]+'
patterns=(
  "${builder}([^;&|]*[[:space:]])?push$end"
  "${builder}.*--push$end"
  "${builder}.*push=[\"']?(t|1)"
  "${builder}.*type=registry"
  "${builder}([^;&|]*[[:space:]])?(imagetools[[:space:]]+create|trust[[:space:]]+sign)$end"
  "${copier}([^;&|]*[[:space:]])?(push|copy|cp|sync)$end"
  "${okteto}((preview|pipeline)[[:space:]]+)?(build|deploy)$end"
  "(^|[;&|(])[[:space:]]*[^[:space:]]*push-image\.sh"
)
for pattern in "${patterns[@]}"; do
  if grep -qiE -- "$pattern" <<<"$command"; then
    echo "Blocked: the images that fix-cves builds must stay on this machine, and this command can push one. Don't look for another way to push it." >&2
    exit 2
  fi
done
exit 0
