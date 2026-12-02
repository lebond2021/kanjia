import os
import json
import subprocess
import urllib.request

BASE = "http://192.168.50.20:8600"
PASS = os.environ.get("KANJIA_PASS", "")
tok = open("scripts/_tok.txt").read().strip()
seg = open("scripts/_seg.txt").read().strip()
print("seg", seg, "token len", len(tok))
