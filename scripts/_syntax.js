// Syntax-check ES modules by stripping import/export so plain `node --check` can parse them.
const fs = require("fs");
const path = require("path");
const { execFileSync } = require("child_process");
const os = require("os");

const dir = process.argv[2];
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "kjchk-"));
let bad = 0;
for (const f of fs.readdirSync(dir, { recursive: true })) {
  if (!String(f).endsWith(".js")) continue;
  const p = path.join(dir, String(f));
  let s = fs.readFileSync(p, "utf8");
  s = s.replace(/^\s*import[^;]+;\s*$/gm, "").replace(/^\s*export\s+/gm, "");
  const t = path.join(tmp, String(f).replace(/[\\/]/g, "_"));
  fs.writeFileSync(t, s);
  try {
    execFileSync(process.execPath, ["--check", t], { stdio: "pipe" });
  } catch (e) {
    bad++;
    console.log("SYNTAX " + f + "\n" + String(e.stderr || e.message).split("\n").slice(0, 6).join("\n"));
  }
}
console.log(bad ? bad + " file(s) failed" : "all modules parse");
