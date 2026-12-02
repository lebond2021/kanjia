// Rewrites store methods to go through the serialised helpers.
const fs = require("fs");
const path = require("path");
const dir = path.join("internal", "store");
let files = 0, execs = 0, queries = 0;
for (const name of fs.readdirSync(dir)) {
  if (!name.endsWith(".go") || name.endsWith("_test.go") || name === "store.go") continue;
  const p = path.join(dir, name);
  const src = fs.readFileSync(p, "utf8");
  const before = src;
  const out = src
    .split("s.db.ExecContext(").join("s.exec(")
    .split("s.db.QueryContext(").join("s.query(");
  execs += (src.match(/s\.db\.ExecContext\(/g) || []).length;
  queries += (src.match(/s\.db\.QueryContext\(/g) || []).length;
  if (out !== before) {
    fs.writeFileSync(p, out, "utf8");
    files++;
  }
}
console.log(`files ${files} exec ${execs} query ${queries}`);
