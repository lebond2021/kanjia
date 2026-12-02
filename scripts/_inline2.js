const fs = require("fs");
const path = require("path");
const dir = process.argv[2];

const RULES = [
  ['margin:0', 'm0'],
  ['margin-left:8px', 'ml-2'],
  ['margin-bottom:8px', 'mb-2'],
  ['align-items:start', 'items-start'],
  ['cursor:pointer', 'clickable'],
  ['font-size:11px;margin-top:6px', 'fs-11 mt-1'],
  ['min-height:28px;font-size:12px', 'select-sm'],
];

let removed = 0;
for (const f of fs.readdirSync(dir)) {
  if (!f.endsWith(".js")) continue;
  const p = path.join(dir, f);
  const orig = fs.readFileSync(p, "utf8");
  let s = orig;
  for (const [decl, cls] of RULES) {
    const attr = `style="${decl}"`;
    const esc = decl.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
    s = s.split(new RegExp(`class="([^"]*)"([^>]*?) style="${esc}"`, "g")).join(`class="$1 ${cls}"$2`);
    s = s.split(attr).join(`class="${cls}"`);
  }
  if (s !== orig) {
    fs.writeFileSync(p, s);
    const before = (orig.match(/style="/g) || []).length;
    const after = (s.match(/style="/g) || []).length;
    removed += before - after;
    console.log(`${f}: ${before} -> ${after}`);
  }
}
console.log("removed:", removed);
