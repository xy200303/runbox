#!/bin/sh
set -eu
python3 -c 'a, b = map(int, open("input.txt").read().split()); print(a * b)' > answer.txt
