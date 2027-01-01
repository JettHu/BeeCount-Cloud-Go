"""Run the official API comparison from a clean checkout without networked git operations."""

import subprocess
import sys
from pathlib import Path

from test_paths import official, root

if not __debug__:
    raise SystemExit("Do not disable test assertions")
if not (official / "src/main.py").is_file():
    raise SystemExit("Set BC_OFFICIAL_ROOT to the official BeeCount-Cloud checkout")
if (official / ".git").exists():
    print(
        "Official reference",
        subprocess.check_output(
            ["git", "-C", official, "rev-parse", "HEAD"], text=True
        ).strip(),
        flush=True,
    )
else:
    print("Using source archive", official, flush=True)
for script in [
    "auth_diff",
    "boundary_diff",
    "golden",
    "sync_diff",
    "mobile_diff",
    "ios_flow",
    "extended_diff",
    "supplement_diff",
    "factor_diff",
    "rates_diff",
    "access_diff",
    "mcp_diff",
    "files_diff",
    "workspace_diff",
    "admin_diff",
    "backup_diff",
    "ai_diff",
    "docs_diff",
]:
    print("Running", script, flush=True)
    subprocess.run([sys.executable, root / (script + ".py")], cwd=root, check=True)
