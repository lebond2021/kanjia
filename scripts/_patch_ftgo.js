const fs = require("fs");
const p = "internal/web/dist/assets/js/views/settings.js";
let s = fs.readFileSync(p, "utf8");
const head = '    body.querySelector("#ftGo").onclick = async (e) => {';
if (!s.includes(head)) throw new Error("ftGo handler not found");
s = s.split(head).join(head + "\n      const btn = e.currentTarget;");
s = s.split('      e.currentTarget.disabled = true;\n      const out = body.querySelector("#ftOut");')
  .join('      btn.disabled = true;\n      const out = body.querySelector("#ftOut");');
s = s.split('      e.currentTarget.disabled = false;\n    };\n  }\n\n  function renderMaint')
  .join('      btn.disabled = false;\n    };\n  }\n\n  function renderMaint');
s = s.split('${f.match || "—"}').join('${f.matched ? f.match : "—"}');
fs.writeFileSync(p, s);
console.log("patched", s.includes("const btn = e.currentTarget;"), s.includes("f.matched ? f.match"));
