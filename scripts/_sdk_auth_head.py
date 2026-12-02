"""Print the head of the SDK authorize module (QR login flow)."""
import pathlib

p = pathlib.Path("/tmp/minvr_sdk/miloco-sdk-main/miloco_sdk/plugin/authorize.py")
lines = p.read_text(errors="replace").splitlines()
print("total", len(lines))
for i, line in enumerate(lines[:230], 1):
    print(f"{i:4d} {line}")
