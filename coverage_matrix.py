"""Pair observed HTTP operations with a reviewed inventory, never recording request data."""

import json
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path

root = Path(__file__).resolve().parent
routes = json.loads((root / "official_contract.json").read_text())["routes"]
patterns = {k: re.compile(re.sub(r"\{[^}]+\}", "[^/]+", k)) for k in routes}


def record(target, method, path, status):
    key = method + " " + path.split("?", 1)[0]
    template = next((t for t, p in patterns.items() if p.fullmatch(key)), None)
    if template:
        with open(os.environ["BC_ROUTE_TRACE"], "a") as f:
            print(target, status, template, file=f)


def report(trace):
    implemented = set((root / "go_routes.txt").read_text().splitlines())
    if implemented - routes.keys():
        raise ValueError("Review removed routes: " + str(implemented - routes.keys()))
    seen = {}
    for line in trace.read_text().splitlines():
        target, code, k = line.split(" ", 2)
        seen.setdefault((target, k), set()).add(int(code))
    lines = [
        "# 官方 HTTP 接口覆盖矩阵",
        "",
        "基于 official_contract.json 和人工核对的 go_routes.txt。状态码来自同一次 parity.py。只统计双方均有 2xx 的操作。命中路由不保证所有字段和异常分支一致。空白表示该轮未调用。WebSocket、CLI 和单独的 Go 单元测试不计入。",
        "",
        "| 官方方法与路径 | Go 路由 | 官方 HTTP | Go HTTP |",
        "|---|---|---|---|",
    ]
    hits = 0
    for k in sorted(routes):
        pair = [sorted(seen.get((target, k), [])) for target in ["P", "G"]]
        if all(any(200 <= n < 300 for n in codes) for codes in pair):
            if k not in implemented:
                raise ValueError("unclassified route " + k)
            hits += 1
        lines.append(
            "| `"
            + k
            + "` | "
            + ("已实现" if k in implemented else "未实现")
            + " | "
            + " | ".join(", ".join(map(str, c)) for c in pair)
            + " |"
        )
    summary = f"官方 {len(routes)} 项，Go 已接入 {len(implemented)} 项，双端成功调用 {hits} 项，已接入但缺双端成功样本 {len(implemented) - hits} 项，未接入 {len(routes) - len(implemented)} 项。"
    paired = {
        k: {
            n
            for n in seen.get(("P", k), set()) & seen.get(("G", k), set())
            if 400 <= n < 500
        }
        for k in implemented
    }
    summary += f"其中 {sum(bool(v) for v in paired.values())} 项在双方均观察到至少一个相同 4xx 状态码。"
    non_auth = sum(bool(v - {401}) for v in paired.values())
    summary += f"排除 401 后，双方均观察到相同 4xx 的操作有 {non_auth} 项。"
    lines[2:2] = [
        "相同状态码可能来自不同的输入，不能代表错误内容或权限规则相同。管理员字段检查范围见 [admin_diff.py](admin_diff.py)，按路由比较本轮成功响应出现的 JSON 字段路径，另有关键值和权限断言。空列表不验证元素字段。",
        "",
    ]
    print(summary)
    lines[1:1] = ["", summary]
    return "\n".join(lines) + "\n"


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as d:
        trace = Path(d) / "trace"
        subprocess.run(
            [sys.executable, root / "parity.py"],
            check=True,
            env=dict(os.environ, BC_ROUTE_TRACE=str(trace)),
        )
        text = report(trace)
        dest = root / "COVERAGE.md"
        if "--check" in sys.argv:
            if dest.read_text() != text:
                raise SystemExit("Regenerate COVERAGE.md and review changes")
        else:
            dest.write_text(text)
