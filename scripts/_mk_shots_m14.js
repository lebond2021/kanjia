const fs = require("fs");
let s = fs.readFileSync("scripts/_shots_m13.js", "utf8");
s = s.replace(/M13: settings → 人脸识别[^\n]*/, "M14: settings → 计划与保留（列表 + 编辑弹窗）");
s = s.replace(/runs", "m13"/, `runs", "m14"`);
s = s.replace(/kj-chrome-m13s-/, "kj-chrome-m14s-");
s = s.replace(/const PORT = 9341;/, "const PORT = 9342;");
const tail = s.indexOf("    // settings → 人脸识别");
const head = s.slice(0, tail);
const body = `    // settings → 计划与保留
    await go("#/settings?sec=plan", 2800);
    const listed = await evalJS(\`(async () => {
      const nav = document.querySelector('#setNav [data-sec="plan"]');
      if (nav && !document.querySelector("#plAdd")) nav.click();
      for (let i = 0; i < 40; i++) {
        await new Promise(r => setTimeout(r, 250));
        if (document.getElementById("plAdd")) break;
      }
      return { add: !!document.getElementById("plAdd"), cards: document.querySelectorAll("#view .card").length };
    })()\`);
    console.log("plan section", listed);
    await shot("settings-plan.png");

    // 编辑弹窗
    await evalJS(\`document.getElementById("plAdd").click(); "opened"\`);
    await sleep(900);
    const modal = await evalJS(\`(() => ({ open: !!document.getElementById("planName"),
      title: (document.querySelector(".modal h3") || {}).textContent || "" }))()\`);
    console.log("modal", modal);
    await shot("settings-plan-modal.png");
  } finally {
    try { ws && ws.close(); } catch {}
    chrome.kill();
  }
}

main().then(() => process.exit(0)).catch((e) => { console.error(e); process.exit(1); });
`;
fs.writeFileSync("scripts/_shots_m14.js", head + body);
console.log("written", (head + body).length);
