#!/usr/bin/env python3
"""Validate docs/protocol/examples/*.json against docs/protocol/schema/*.json.

Usage: pip install jsonschema && python3 docs/protocol/validate_examples.py
"""
import glob
import json
import os
import sys

from jsonschema import Draft202012Validator
from referencing import Registry, Resource

HERE = os.path.dirname(os.path.abspath(__file__))


def schema_for(name: str) -> str:
    if "error" in name:
        return "error.json"
    if "hello.request" in name:
        return "hello.request.json"
    if "request" in name:
        return "report.request.json"
    return "response.json"


def main() -> int:
    schemas = {}
    for f in glob.glob(os.path.join(HERE, "schema", "*.json")):
        with open(f) as fh:
            schemas[os.path.basename(f)] = json.load(fh)
    registry = Registry().with_resources(
        (s["$id"], Resource.from_contents(s)) for s in schemas.values()
    )
    failed = 0
    for f in sorted(glob.glob(os.path.join(HERE, "examples", "*.json"))):
        name = os.path.basename(f)
        sch = schema_for(name)
        with open(f) as fh:
            body = json.load(fh)
        errors = list(Draft202012Validator(schemas[sch], registry=registry).iter_errors(body))
        status = "OK" if not errors else "FAIL"
        print(f"{status:4} {name} ({sch})")
        for e in errors:
            print(f"     {e.json_path}: {e.message}")
        failed += bool(errors)
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
