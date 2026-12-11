#!/usr/bin/env python3
"""Summarize `go test -json` output: tests passed/failed/skipped, plus
package-level failures (e.g. build errors), which per-test counts miss.

    go test ./... -json | python3 scripts/summarize_tests.py
Exit status is 1 if any test or package failed.
"""
import collections
import json
import sys

tests = collections.Counter()
failed_tests, failed_pkgs = [], []
for line in sys.stdin:
    try:
        e = json.loads(line)
    except ValueError:
        continue
    action, pkg = e.get("Action"), e.get("Package", "").split("/omni/")[-1]
    if action not in ("pass", "fail", "skip"):
        continue
    if e.get("Test"):
        tests[action] += 1
        if action == "fail":
            failed_tests.append(f"{pkg} {e['Test']}")
    elif action == "fail":
        failed_pkgs.append(pkg)
print(f"tests: {tests['pass']} passed, {tests['fail']} failed, {tests['skip']} skipped; "
      f"packages failed: {len(failed_pkgs)}")
for p in failed_pkgs:
    print("  FAIL package", p)
for t in failed_tests[:50]:
    print("  FAIL", t)
sys.exit(1 if failed_pkgs or failed_tests else 0)
