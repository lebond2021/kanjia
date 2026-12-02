"""Locate the SDK's QR login implementation and print the relevant functions."""
import pathlib
import re

roots = [p for p in pathlib.Path("/tmp").glob("**/miloco_sdk") if p.is_dir()]
print("roots:", roots)
needles = ("loginUrl", "longPolling", "userAuthorization", "get_token", "qr")
for root in roots:
    for f in root.rglob("*.py"):
        try:
            text = f.read_text(errors="replace")
        except OSError:
            continue
        hits = [n for n in needles if n in text]
        if hits:
            print(f"\n=== {f} hits={hits}")
            for m in re.finditer(r"def (login|qr|authorize|complete|poll)[\w_]*\(", text):
                start = m.start()
                nxt = text.find("\ndef ", start + 1)
                chunk = text[start: start + 2600 if nxt < 0 else min(nxt, start + 2600)]
                print("----")
                print(chunk)
