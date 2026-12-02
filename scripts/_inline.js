// Collapse repeated static inline styles into utility classes.
// Only exact literal strings are touched; dynamic styles (${...}) are left alone.
const fs = require("fs");
const path = require("path");

const RULES = [
  ['font-size:12px', 'fs-12'],
  ['font-size:13px', 'fs-13'],
  ['margin-top:8px', 'mt-2'],
  ['margin-top:10px', 'mt-2'],
  ['margin-top:12px', 'mt-3'],
  ['margin-top:14px', 'mt-3'],
  ['margin-bottom:10px', 'mb-2'],
  ['margin-bottom:12px', 'mb-3'],
  ['margin-bottom:14px', 'mb-3'],
  ['text-align:center', 'center'],
  ['align-self:end', 'self-end'],
];

const dir = process.argv[2];
let total = 0;
for (const f of fs.readdirSync(dir)) {
  if (!f.endsWith(".js")) continue;
  const p = path.join(dir, f);
  let s = fs.readFileSync(p, "utf8");
  const before = (s.match(/style="/g) || []).length;
  for (const [decl, cls] of RULES) {
    const attr = `style="${decl}"`;
    // element already has a class attribute: merge the utility into it
    s = s.split(new RegExp(`class="([^"]*)"([^>]*?) ${attr.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}`, "g"))
      .join(`class="$1 ${cls}"$2`);
    // no class attribute at all
    s = s.split(attr).join(`class="${cls}"`);
  }
  if (s !== fs.readFileSync(p, "utf8")) {
    fs.writeFileSync(p, s);
    const after = (s.match(/style="/g) || []).length;
    console.log(`${f}: ${before} -> ${after}`);
    total += before - after;
  }
}
console.log("removed:", total);
