// views/sd.js — what the camera recorded on its own card.
//
// This is the copy that exists when the NAS was off or the network was down, so
// it is worth a page of its own. Playback costs the camera its live session:
// the model refuses a third connection, so the runtime steps the live pipeline
// aside while a viewer is here.

import { api, mediaURL } from "../api.js";
import { lensList } from "../store.js";
import { esc, pad } from "../util.js";
import { toast } from "../ui.js";

const KIND = { normal: "普通", motion: "移动", alarm: "报警" };

// The card stores HEVC, and most browsers have no decoder for it. Asking for a
// re-encode is slower to start but actually plays; copying is the better default
// only where the browser can handle it.
const HEVC = (() => {
  try { return !!document.createElement("video").canPlayType('video/mp4; codecs="hvc1"'); } catch { return false; }
})();

const hms = (unix) => {
  const d = new Date(unix * 1000);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
};

const dur = (sec) => {
  const s = Math.max(0, Math.round(sec));
  const m = Math.floor(s / 60);
  return m ? `${m}:${pad(s % 60)}` : `${s} 秒`;
};

// A slice that starts at 23:59 belongs to the previous day: saying so avoids a
// row that looks like tonight's footage but plays yesterday's.
const stamp = (unix, day) => {
  const d = new Date(unix * 1000);
  const md = `${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  return md === day ? hms(unix) : `${md} ${hms(unix)}`;
};

export async function render(root, query = {}) {
  const lenses = lensList();
  if (!lenses.length) {
    root.innerHTML = `<div class="empty">还没有镜头可以回看。</div>`;
    return;
  }

  let lens = query.lens && lenses.find((l) => l.id === query.lens) ? query.lens : lenses[0].id;
  let speed = Number(localStorage.getItem("kanjia_sd_speed") || 4);
  let days = [];
  let day = "";
  let segments = [];
  let playing = null;

  root.innerHTML = `
    <div class="page-head">
      <div><h2>SD 卡</h2>
        <p class="sub">相机自己存的那一份。播放时这台相机要让出连接，实时画面会短暂中断。</p></div>
    </div>
    <div class="toolbar">
      <label class="toolbar-field">镜头
        <select id="sdLens">
          ${lenses.map((l) => `<option value="${esc(l.id)}"${l.id === lens ? " selected" : ""}>${esc(l.name)}</option>`).join("")}
        </select>
      </label>
      <label class="toolbar-field">日期
        <select id="sdDay"></select>
      </label>
      <div class="seg" id="sdSpeed">
        ${[1, 4, 16].map((s) => `<button data-s="${s}" class="${s === speed ? "on" : ""}">${s}×</button>`).join("")}
      </div>
      <button class="btn" id="sdReload">刷新</button>
      <span class="toolbar-note" id="sdNote"></span>
    </div>
    <div class="table-wrap scroll" style="max-height:300px">
      <table class="tbl tight">
        <thead><tr><th>开始</th><th>时长</th><th>类型</th><th></th></tr></thead>
        <tbody id="sdRows"><tr><td colspan="4" class="empty">正在读相机的索引…</td></tr></tbody>
      </table>
    </div>
    <div id="sdPlayer" style="margin-top:12px"></div>
  `;

  const $lens = root.querySelector("#sdLens");
  const $day = root.querySelector("#sdDay");
  const $rows = root.querySelector("#sdRows");
  const $note = root.querySelector("#sdNote");
  const $player = root.querySelector("#sdPlayer");

  const camID = () => lens.split("#")[0];

  function renderDays() {
    if (!days.length) {
      $day.innerHTML = `<option>没有录像</option>`;
      return;
    }
    if (!days.includes(day)) day = days[0];
    $day.innerHTML = days.map((d) => `<option value="${d}"${d === day ? " selected" : ""}>${d}</option>`).join("");
  }

  function renderRows() {
    if (!segments.length) {
      $rows.innerHTML = `<tr><td colspan="4" class="empty">这一天相机上没有录像。</td></tr>`;
      return;
    }
    $rows.innerHTML = segments.map((s, i) => `
      <tr data-i="${i}" class="${playing && playing.start === s.start ? "on" : ""}">
        <td>${stamp(s.start, day)}</td>
        <td>${dur(s.duration)}</td>
        <td><span class="badge ${s.kind === "motion" ? "ok dot" : s.kind === "alarm" ? "err" : ""}">${KIND[s.kind] || s.kind}</span></td>
        <td><button class="btn tiny" data-play="${i}">播放</button></td>
      </tr>`).join("");
  }

  async function load(keepPlayer) {
    $note.textContent = "";
    try {
      const d = await api(`/api/cameras/${encodeURIComponent(camID())}/sd/timeline${day ? `?day=${day}` : ""}`);
      days = d.days || [];
      segments = d.segments || [];
      renderDays();
      renderRows();
      if (!keepPlayer) {
        $player.innerHTML = "";
        playing = null;
      }
      $note.textContent = `${segments.length} 段 · 共 ${days.length} 天`;
    } catch (e) {
      $rows.innerHTML = `<tr><td colspan="4" class="empty">${esc(e.message || "读不到索引")}</td></tr>`;
      toast(e.message || "读不到相机的索引", "err");
    }
  }

  function play(i) {
    const s = segments[i];
    if (!s) return;
    playing = s;
    renderRows();
    // Drop the previous stream first: the camera only serves one playback at a
    // time, and the server has to see the old request end before taking this one.
    const prev = $player.querySelector("video");
    if (prev) { prev.pause(); prev.removeAttribute("src"); prev.load(); }
    const src = mediaURL(`/api/sd/${encodeURIComponent(lens)}/stream?from=${s.start}&speed=${speed}${HEVC ? "" : "&v=h264"}`);
    $player.innerHTML = `
      <div class="msg info" style="margin-bottom:8px">
        正在播放 ${hms(s.start)} 起的录像（${speed}×${HEVC ? "" : "，这台浏览器放不了 HEVC，服务端在转码"}）。这台相机的实时画面此刻是断开的，关掉播放即恢复。
      </div>
      <video id="sdVideo" controls autoplay playsinline
             style="width:100%;max-height:62vh;background:#000;border-radius:8px" src="${src}"></video>`;
    const v = $player.querySelector("#sdVideo");
    v.addEventListener("error", () => {
      $player.insertAdjacentHTML("afterbegin", `<div class="msg warn">这一段播不出来，换一段或降低倍速再试。</div>`);
    });
  }

  $lens.addEventListener("change", () => {
    lens = $lens.value;
    day = "";
    load(false);
  });
  $day.addEventListener("change", () => {
    day = $day.value;
    load(false);
  });
  root.querySelector("#sdSpeed").addEventListener("click", (e) => {
    const b = e.target.closest("[data-s]");
    if (!b) return;
    speed = Number(b.dataset.s);
    localStorage.setItem("kanjia_sd_speed", String(speed));
    root.querySelectorAll("#sdSpeed button").forEach((x) => x.classList.toggle("on", x === b));
    if (playing) play(segments.findIndex((s) => s.start === playing.start));
  });
  root.querySelector("#sdReload").addEventListener("click", () => load(false));
  $rows.addEventListener("click", (e) => {
    const b = e.target.closest("[data-play]");
    if (b) {
      play(Number(b.dataset.play));
      return;
    }
    const tr = e.target.closest("tr[data-i]");
    if (tr) play(Number(tr.dataset.i));
  });

  await load(false);
}
