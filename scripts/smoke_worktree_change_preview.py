#!/usr/bin/env python3
"""Run the real-browser smoke test for changes in multiple Git worktrees.

The existing file-diff smoke already covers the end-to-end change preview,
including staged and unstaged edits in separate linked worktrees. Keep this
entry point as a descriptive alias so the browser fixture and assertions stay
implemented in one place.
"""

from __future__ import annotations

import runpy
import sys
from pathlib import Path


def main() -> int:
    smoke_script = Path(__file__).with_name("smoke_worktree_file_diff.py")
    namespace = runpy.run_path(str(smoke_script))
    return namespace["main"]()


if __name__ == "__main__":
    sys.exit(main())
