const fs = require("fs");
const path = process.argv[2] || "internal/web/dist/index.html";
const html = fs.readFileSync(path, "utf8");
const m = html.match(/<script>([\s\S]*?)<\/script>/);
if (!m) { console.log("no <script> block"); process.exit(1); }
const js = m[1];
fs.writeFileSync("dist/_inline.js", js);
try {
  new Function(js);
  console.log("js syntax OK, bytes=" + js.length + ", lines=" + js.split("\n").length);
} catch (e) {
  console.log("SYNTAX ERROR: " + e.message);
  process.exit(1);
}
const names = ["switchTab", "render", "renderSystem", "startXiaomiLogin", "pollXiaomiLogin", "closeXiaomiLogin", "saveSettings", "openEvent", "boot"];
for (const n of names) {
  const re = new RegExp("function " + n + "\\s*\\(");
  if (!re.test(js)) console.log("MISSING function " + n);
}
const handlers = [...js.matchAll(/onclick="([A-Za-z_$][\w$]*)\(/g)].map((x) => x[1]);
const uniq = [...new Set(handlers)];
for (const h of uniq) {
  const re = new RegExp("function " + h + "\\s*\\(");
  if (!re.test(js)) console.log("MISSING handler " + h);
}
console.log("handlers=" + uniq.join(","));
