// Deeper debug: inspect the confirm dialog's handler and what happens on click.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");
const APP = "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9340;
const CHROME = "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let ws, id = 0;
const pending = new Map();
const send = (m, p = {}) => new Promise((res, rej) => { const i = ++id; pending.set(i, { res, rej }); ws.send(JSON.stringify({ id: i, method: m, params: p })); });
const ev = async (expr) => {
  const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
  return r.exceptionDetails ? { error: r.exceptionDetails.exception?.description } : r.result.value;
};

(async () => {
  const chrome = spawn(CHROME, ["--headless=new", "--disable-gpu", "--no-first-run", "--incognito",
    `--remote-debugging-port=${PORT}`, "--user-data-dir=" + path.join(os.tmpdir(), "kjdbg2-" + Date.now()), "about:blank"], { stdio: "ignore" });
  try {
    for (let i = 0; i < 80; i++) { try { await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; } catch { await sleep(250); } }
    const t = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    ws = new WebSocket(t.webSocketDebuggerUrl);
    await new Promise((r, j) => { ws.onopen = r; ws.onerror = j; });
    ws.addEventListener("message", (m) => {
      const msg = JSON.parse(m.data);
      if (msg.id && pending.has(msg.id)) { const p = pending.get(msg.id); pending.delete(msg.id); msg.error ? p.rej(new Error(JSON.stringify(msg.error))) : p.res(msg.result); }
      if (msg.method === "Runtime.exceptionThrown") console.log("PAGE-EXC", msg.params.exceptionDetails.exception?.description?.split("\n")[0]);
      if (msg.method === "Runtime.consoleAPICalled") console.log("PAGE-LOG", (msg.params.args || []).map(a => a.value ?? a.description).join(" "));
    });
    await send("Runtime.enable"); await send("Page.enable"); await sleep(1800);
    await ev(`(async()=>{const r=await fetch("/api/auth/login",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({username:"admin",password:${JSON.stringify(PASS)}})});const d=await r.json();localStorage.setItem("kanjia_token",d.token||"");return r.status})()`);
    await send("Page.navigate", { url: APP + "#/settings?sec=face" }); await sleep(2200);
    await ev(`location.reload()`); await sleep(3000);
    await ev(`document.querySelector('[data-sec="face"]').click()`); await sleep(1200);
    // hook confirmDialog resolution via patching? simpler: click and inspect
    console.log("open", await ev(`(() => { const b=document.querySelector("[data-person-del]"); if(!b) return "no-row"; b.click(); return "clicked"; })()`));
    await sleep(500);
    console.log("yes props", await ev(`(() => { const y=document.querySelector("[data-yes]"); if(!y) return "none"; return {hasOnclick: typeof y.onclick, text:y.textContent.trim(), parent:y.parentElement.className}; })()`));
    console.log("call onclick", await ev(`(() => { const y=document.querySelector("[data-yes]"); if(!y||!y.onclick) return "no-handler"; try { y.onclick(new MouseEvent("click")); return "called"; } catch(e){ return "threw:"+e.message; } })()`));
    await sleep(1500);
    console.log("modal left", await ev(`!!document.querySelector(".modal")`));
    console.log("toasts", await ev(`[...document.querySelectorAll("#toasts .toast")].map(t=>t.textContent.trim())`));
    console.log("persons", await ev(`(async()=>(await (await fetch("/api/persons",{headers:{Authorization:"Bearer "+localStorage.getItem("kanjia_token")}})).json()).persons.map(p=>p.id+":"+p.name))()`));
  } finally { try { ws && ws.close(); } catch {} chrome.kill(); }
})().then(() => process.exit(0)).catch((e) => { console.error(e); process.exit(1); });
