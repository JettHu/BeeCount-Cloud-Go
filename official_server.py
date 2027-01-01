"""Start an isolated, unmodified BeeCount-Cloud FastAPI checkout for parity tests."""

import logging
import os
import sys
from contextlib import asynccontextmanager
from pathlib import Path

import uvicorn

# Keep synthetic account identifiers and transient import tokens out of CI logs.
# Warnings and failures still reach stderr.
if os.environ.get("BC_QUIET_FIXTURES") == "1":
    logging.disable(logging.INFO)

sys.path.insert(0, str(Path(sys.argv[1]).resolve()))
from src import models  # noqa: F401
from src.database import Base, engine

Base.metadata.create_all(bind=engine)
from src.main import app

# Start only MCP for its differential suite. Do not launch background jobs.
mcp_fixture = os.getenv("TEST_MCP_LIFESPAN") == "1"
if mcp_fixture:
    from src.main import mcp_server

    @asynccontextmanager
    async def mcp_only(_app):
        async with mcp_server.mcp.session_manager.run():
            yield

    app.router.lifespan_context = mcp_only

uvicorn.run(
    app,
    host="127.0.0.1",
    port=int(os.environ["PORT"]),
    lifespan="on" if mcp_fixture else "off",
    access_log=False,
    log_level="error",
)
