"""Print the miloco SDK authorize implementation so our Go flow can mirror it."""
import pathlib
import sys

candidates = list(pathlib.Path("/tmp").glob("minvr_sdk*/miloco-sdk-main/miloco_sdk/plugin/authorize.py"))
candidates += list(pathlib.Path("/tmp").glob("**/miloco_sdk/plugin/authorize.py"))
if not candidates:
    print("not found")
    sys.exit(1)
p = candidates[0]
print("FILE", p)
print(p.read_text(errors="replace"))
