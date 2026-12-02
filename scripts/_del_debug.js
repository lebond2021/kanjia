// Debug: does clicking [data-yes] actually fire DELETE /api/persons/{id}?
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const APP = "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9339;
const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let ws, id = 0;
const pending = new Map();
const send = (method, params = {}) => new Promise((res, rej) => {
  const i = ++id;
  pending.set(i, { res, rej });
  ws.send(JSON.stringify({ id: i, method, params }));
});
const ev = async (expr) => {
  const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
  if (r.exceptionDetails) return { error: r.exceptionDetails.exception?.description || "exception" };
  return r.result.value;
};

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
    "--incognito", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-chrome-dbg-" + Date.now()),
    "about:blank",
  ], { stdio: "ignore" });

  try {
    let version = null;
    for (let i = 0; i < 80; i++) {
      try { version = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; }
      catch (_) { await sleep(250); }
    }
    if (!version) throw new Error("chrome did not expose CDP");
    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });

    ws.addEventListener("message", (m) => {
      const msg = JSON.parse(m.data);
      if (msg.id && pending.has(msg.id)) {
        const { res, rej } = pending.get(msg.id);
        pending.delete(msg.id);
        msg.error ? rej(new Error(JSON.stringify(msg.error))) : res(msg.result);
      } else if (msg.method === "Network.requestWillBeSent") {
        const u = msg.params.request.url;
        if (u.includes("/api/persons")) console.log("NET", msg.params.request.method, u);
      }
    });

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Network.enable");
    await sleep(2000);

    console.log("login", await ev(`(async () => {
      const r = await fetch("/api/auth/login", {method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({username:"admin",password:${JSON.stringify(PASS)}})});
      const d = await r.json();
      localStorage.setItem("kanjia_token", d.token || "");
      return r.status;
    })()`));
    await send("Page.navigate", { url: APP + "#/settings?sec=face" });
    await sleep(2500);
    await ev(`location.reload()`);
    await sleep(3000);
    await ev(`(() => { const n=document.querySelector('[data-sec="face"]'); if(n) n.click(); return !!n; })()`);
    await sleep(1500);

    console.log("rows", await ev(`[...document.querySelectorAll("[data-person-del]")].map(b=>b.dataset.personDel)`));
    console.log("create", await ev(`(async () => {
      const r = await fetch("/api/persons", {method:"POST",headers:{"Content-Type":"application/json",Authorization:"Bearer "+localStorage.getItem("kanjia_token")},body:JSON.stringify({name:"DBG-"+(Date.now()%10000)})});
      return r.status;
    })()`));
    await ev(`(() => { const n=document.querySelector('[data-sec="face"]'); if(n) n.click(); return 1; })()`);
    await sleep(1500);

    console.log("click del", await ev(`(() => { const b=document.querySelector("[data-person-del]"); if(!b) return "none"; b.click(); return b.dataset.personDel; })()`));
    await sleep(700);
    console.log("modal", await ev(`(() => { const y=document.querySelector("[data-yes]"); return y ? {text:y.textContent.trim(), inModal:!!y.closest(".modal"), disabled:y.disabled} : "no-yes"; })()`));
    console.log("click yes", await ev(`(() => { const y=document.querySelector("[data-yes]"); if(!y) return "none"; y.click(); return "clicked"; })()`));
    await sleep(1800);
    console.log("toasts", await ev(`[...document.querySelectorAll("#toasts .toast")].map(t=>t.textContent.trim())`));
    console.log("rows after", await ev(`[...document.querySelectorAll("[data-person-del]")].map(b=>b.dataset.personDel)`));
    console.log("api after", await ev(`(async () => (await (await fetch("/api/persons",{headers:{Authorization:"Bearer "+localStorage.getItem("kanjia_token")}})).json()).persons.map(p=>p.id+":"+p.name))()`));
  } finally {
    try { ws && ws.close(); } catch (_) {}
    chrome.kill();
  }
}

main().then(() => process.exit(0)).catch((e) => { console.error(e); process.exit(1); });
