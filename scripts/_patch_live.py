import io

p = "internal/web/dist/assets/js/views/live.js"
s = io.open(p, encoding="utf-8").read()
old = 'let quality = localStorage.getItem("kanjia_live_quality") || "720";\nif (![...qualitySel.options].some((o) => o.value === quality)) quality = "720";'
new = (
    "// Default comes from the server config so a fresh browser matches what the\n"
    "// daemon sends; an explicit user choice in this browser always wins.\n"
    'const cfgCodec = (S.cfg && S.cfg.live_codec) === "hevc" ? "hevc" : "h264";\n'
    "const cfgHeight = (S.cfg && S.cfg.live_height) || 720;\n"
    'let quality = localStorage.getItem("kanjia_live_quality") || (cfgCodec === "hevc" ? "hevc" : String(cfgHeight));\n'
    'if (![...qualitySel.options].some((o) => o.value === quality)) quality = "720";'
)
assert old in s, "pattern not found"
s = s.replace(old, new)
if 'import { S,' not in s:
    s = s.replace('import { lensName', 'import { S, lensName', 1)
io.open(p, "w", encoding="utf-8", newline="\n").write(s)
print("live ok", 'import { S,' in s)
