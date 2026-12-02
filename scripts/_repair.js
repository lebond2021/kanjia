// Repair the damage from the earlier split/join replacement (literal $1/$2 in
// class attributes). One tag at a time; anything ambiguous is reported.
const fs = require("fs");
const path = require("path");

const dir = process.argv[2];
const TOKEN = /class="\$1 ([^"]*)"\$2/g;
const BOUNDARY = /\s(?:id|title|data-[\w-]+|role|aria-[\w-]+|tabindex|type|value|checked|disabled|href|src)="|>/;

function repairTag(tag) {
  TOKEN.lastIndex = 0;
  const parts = tag.split(TOKEN);
  if (parts.length < 3) return null;
  const util = parts[1];
  const first = parts[2];
  const b = BOUNDARY.exec(first);
  const cls = (b ? first.slice(0, b.index) : first).trim();
  if (!cls || /[${}"<>]/.test(cls)) return null;
  let tail = b ? first.slice(b.index) : "";
  for (let i = 4; i < parts.length; i += 2) tail += parts[i];
  return parts[0] + `class="${cls} ${util}"` + tail;
}

let fixed = 0;
const manual = [];

for (const f of fs.readdirSync(dir)) {
  if (!f.endsWith(".js")) continue;
  const p = path.join(dir, f);
  let s = fs.readFileSync(p, "utf8");
  const orig = s;
  let guard = 0;
  while (s.includes("$1") && guard++ < 200) {
    const i = s.indexOf("$1");
    const lt = s.lastIndexOf("<", i);
    if (lt < 0) break;
    let gt = s.indexOf(">", i);
    if (gt < 0) break;
    // `>` inside a ${...} expression would cut the tag short; extend to the next one
    const expr = s.slice(i, gt);
    if ((expr.match(/\$\{/g) || []).length > (expr.match(/\}/g) || []).length) {
      gt = s.indexOf(">", gt + 1);
      if (gt < 0) break;
    }
    const tag = s.slice(lt, gt + 1);
    const out = repairTag(tag);
    if (!out) {
      manual.push(`${f}: ${tag.slice(0, 160)}`);
      // skip past this tag so the loop can progress
      const stamp = `__MANUAL_${manual.length}__`;
      s = s.slice(0, lt) + stamp + s.slice(gt + 1);
      continue;
    }
    s = s.slice(0, lt) + out + s.slice(gt + 1);
    fixed++;
  }
  if (s !== orig) fs.writeFileSync(p, s);
}
console.log("repaired tags:", fixed);
console.log("manual:", manual.length);
for (const m of manual) console.log("  " + m);
