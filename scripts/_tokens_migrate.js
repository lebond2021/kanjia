// One-shot migration: app.css stops holding raw colors.
// Tokens live in tokens.css; this rewrites every literal to a variable and
// drops the duplicated :root block.
const fs = require("fs");
const path = require("path");

const file = path.join(__dirname, "..", "internal", "web", "dist", "assets", "css", "app.css");
let css = fs.readFileSync(file, "utf8");

// 1) drop the old :root block (tokens.css owns it now)
css = css.replace(/:root\{[\s\S]*?\n\}\n/, "/* tokens: see tokens.css */\n");

// 2) literal -> token
const map = [
  ["#0b0e13", "var(--bg)"],
  ["#12171f", "var(--surface)"],
  ["#171d27", "var(--surface-2)"],
  ["#1d2531", "var(--surface-3)"],
  ["#232c39", "var(--line)"],
  ["#2c3746", "var(--line-2)"],
  ["#3a4757", "var(--line-3)"],
  ["#e7edf5", "var(--text)"],
  ["#93a1b3", "var(--dim)"],
  ["#63707f", "var(--faint)"],
  ["#3fb950", "var(--ok)"],
  ["#2ea043", "var(--ok)"],
  ["#35b04a", "var(--ok-hover)"],
  ["#1f5132", "var(--ok-line)"],
  ["#204d31", "var(--ok-line)"],
  ["#0f1f16", "var(--ok-bg)"],
  ["#04210d", "var(--accent-ink)"],
  ["#d29922", "var(--warn)"],
  ["#4d3a12", "var(--warn-line)"],
  ["#1f1808", "var(--warn-bg)"],
  ["#f0c674", "var(--warn-soft)"],
  ["#f85149", "var(--danger)"],
  ["#522524", "var(--danger-line)"],
  ["#552a26", "var(--danger-line)"],
  ["#5c2320", "var(--danger-line)"],
  ["#200f0f", "var(--danger-bg)"],
  ["#2a1512", "var(--danger-hover)"],
  ["#ff9d95", "var(--danger-soft)"],
  ["#4493f8", "var(--info)"],
  ["#1d3a5c", "var(--info-line)"],
  ["#0d1724", "var(--info-bg)"],
  ["#12233a", "var(--info-chip)"],
  ["#2b5791", "var(--info-edge)"],
  ["#cfe3ff", "var(--info-soft)"],
  ["#a371f7", "var(--purple)"],
  ["#db61a2", "var(--pink)"],
  ["#17222e", "var(--bg-glow)"],
  ["#05080c", "var(--bg-elev)"],
  ["#cbd5e1", "var(--text-soft)"],
  ["#1b232e", "var(--zone-off)"],
  ["#26313f", "var(--zone-hover)"],
  ["#7a2b25", "var(--zone-on)"],
  ["#151b24", "var(--skeleton-1)"],
  ["#1b222d", "var(--skeleton-2)"],
  ["#2a3543", "var(--line-3)"],
  ["#141a23", "var(--surface-hover)"],
  ["#0a0d12", "var(--bg-elev)"],
  ["#000", "var(--black)"],
  // rgba overlays
  ["rgba(18,23,31,.86)", "var(--topbar-bg)"],
  ["rgba(11,14,19,.82)", "var(--overlay)"],
  ["rgba(10,13,18,.7)", "var(--overlay-ctl)"],
  ["rgba(10,13,18,.6)", "var(--overlay-soft)"],
  ["rgba(4,6,9,.66)", "var(--scrim)"],
  ["rgba(255,255,255,.14)", "var(--line-invert)"],
  ["rgba(68,147,248,.10)", "var(--info-tint)"],
  ["rgba(210,153,34,.10)", "var(--warn-tint)"],
  ["rgba(210,153,34,.55)", "var(--warn-edge)"],
  ["rgba(248,81,73,.10)", "var(--danger-tint)"],
  ["rgba(248,81,73,.55)", "var(--danger-edge)"],
  ["rgba(0,0,0,.66)", "var(--shadow-strong)"],
  ["rgba(0,0,0,.35)", "var(--shadow-soft)"],
];

for (const [from, to] of map) css = css.split(from).join(to);

// 3) font stacks
css = css.replace(
  /font:14px\/1\.55 -apple-system[^;]+;/,
  "font:var(--fs-base)/var(--lh-base) var(--font-sans);"
);
css = css.replace(
  /font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;/g,
  "font-family:var(--font-mono);"
);

fs.writeFileSync(file, css);
const left = css.match(/#[0-9a-fA-F]{3,8}\b|rgba?\([^)]*\)/g) || [];
console.log("remaining literals:", left.length, left.slice(0, 12));
