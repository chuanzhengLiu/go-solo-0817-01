#!/usr/bin/env bash
# red_check.sh <pkg> <run-pattern> [N]
# 对目标 -run 模式做 N 次（默认 20）独立 -count=1 连跑，统计失败次数。
# 退出码：0 = N/N 全败（红态确认）；1 = 有通过轮或 no-tests-to-run 假 PASS；
# 2 = 找不到 go 或环境错误。
set -u

PKG="${1:?usage: red_check.sh <pkg> <run-pattern> [N]}"
PATTERN="${2:?usage: red_check.sh <pkg> <run-pattern> [N]}"
N="${3:-20}"

GO="$(command -v go || true)"
if [ -z "$GO" ]; then
	for d in "$HOME"/sdk/go*/bin; do
		if [ -x "$d/go" ]; then
			GO="$d/go"
			break
		fi
	done
fi
if [ -z "$GO" ]; then
	echo "red_check: go not found" >&2
	exit 2
fi

fails=0
i=1
while [ "$i" -le "$N" ]; do
	out="$(env -u GOROOT GOPROXY="https://goproxy.cn,direct" GOTOOLCHAIN=local "$GO" test -count=1 "./$PKG/" -run "$PATTERN" 2>&1)"
	rc=$?
	if [ "$rc" -ne 0 ]; then
		if printf '%s' "$out" | grep -q -- '--- FAIL'; then
			fails=$((fails + 1))
		else
			echo "red_check: run $i failed without a test failure (environment error?)" >&2
			printf '%s\n' "$out" >&2
			exit 2
		fi
	else
		if printf '%s' "$out" | grep -q 'no tests to run'; then
			echo "red_check: run $i matched no tests (fake PASS)" >&2
			exit 1
		fi
		echo "red_check: run $i PASSED, expected FAIL" >&2
		exit 1
	fi
	i=$((i + 1))
done

echo "red_check: $fails/$N runs failed as expected"
[ "$fails" -eq "$N" ]
