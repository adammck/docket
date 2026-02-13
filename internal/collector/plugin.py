import json
import re
import sys
import pytest

DEP_RE = re.compile(r"#\s*docket\(dep\):\s*(.+)")


def _scan_dep_pragmas(fspath):
    pragmas = []
    try:
        for line in fspath.read_text().splitlines():
            m = DEP_RE.search(line)
            if m:
                pragmas.append(m.group(1).strip())
    except Exception:
        pass
    return pragmas


def pytest_collection_modifyitems(items, config):
    seen_files = set()
    for item in items:
        markers = [m.name for m in item.iter_markers()]
        fspath = str(item.fspath)
        parts = item.nodeid.split("::", 1)
        file_path = parts[0]
        intra_id = parts[1] if len(parts) > 1 else ""
        entry = {"file_path": file_path, "node_id": intra_id, "markers": markers}
        if fspath not in seen_files:
            seen_files.add(fspath)
            deps = _scan_dep_pragmas(item.fspath)
            if deps:
                entry["dep_pragmas"] = deps
        print(json.dumps(entry))
    sys.stdout.flush()
    pytest.exit("collection complete", returncode=0)
