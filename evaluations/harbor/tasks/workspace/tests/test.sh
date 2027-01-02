#!/bin/sh
set -eu
reward=0
if [ -f answer.txt ] && [ "$(cat answer.txt)" = 42 ]; then
    reward=1
fi
printf '%s\n' "$reward" > logs/verifier/reward.txt
