#!/usr/bin/env python3
"""Wrapper: prefer the Go parity checker (uses the engine's incremental indicators).

  TWELVEDATA_API_KEY=... python3 scripts/indicator_parity.py
"""
import os
import subprocess
import sys

root = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
if not os.environ.get("TWELVEDATA_API_KEY"):
    sys.exit("TWELVEDATA_API_KEY required")
raise SystemExit(subprocess.call(["go", "run", "scripts/indicator_parity.go"], cwd=root))
