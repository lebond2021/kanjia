// carousel.js — rotate through N tiles on a timer.
//
// Dependency free on purpose: the share page has no session and cannot import
// anything that touches the bearer token, but it needs the same rotation as the
// live wall. Everything here is plain DOM plus a timer.

export function createCarousel({ count, sec = 12, onChange, prewarm } = {}) {
  let index = 0;
  let timer = 0;
  let paused = false;
  let running = false;

  const clamp = (i) => (count <= 0 ? 0 : ((i % count) + count) % count);

  function go(i, { manual = false } = {}) {
    index = clamp(i);
    if (onChange) onChange(index, { manual });
    // Start the next stream early so the switch is not a black frame. Only one
    // stream is prewarmed: a 16-lens board must not keep 16 encoders alive.
    if (prewarm) prewarm(clamp(index + 1));
    arm();
  }

  function arm() {
    clearTimeout(timer);
    if (!running || paused || count <= 1) return;
    timer = setTimeout(() => go(index + 1), Math.max(3, sec) * 1000);
  }

  return {
    get index() { return index; },
    get running() { return running; },
    start() {
      running = true;
      go(index);
    },
    stop() {
      running = false;
      clearTimeout(timer);
      timer = 0;
    },
    pause() {
      paused = true;
      clearTimeout(timer);
    },
    resume() {
      if (!paused) return;
      paused = false;
      arm();
    },
    next() { go(index + 1, { manual: true }); },
    prev() { go(index - 1, { manual: true }); },
    jump(i) { go(i, { manual: true }); },
    setSec(v) { sec = v; arm(); },
  };
}

// dots renders one button per item and keeps the active one highlighted.
export function renderDots(host, count, active, onPick) {
  if (!host) return;
  if (host.childElementCount !== count) {
    host.innerHTML = Array.from({ length: count }, (_, i) =>
      `<button class="dot-btn" type="button" data-i="${i}" aria-label="第 ${i + 1} 路"></button>`).join("");
    host.querySelectorAll("[data-i]").forEach((b) => {
      b.onclick = () => onPick(Number(b.dataset.i));
    });
  }
  host.querySelectorAll("[data-i]").forEach((b) => {
    b.classList.toggle("on", Number(b.dataset.i) === active);
  });
}

// pauseOnHover keeps a tile still while the operator is looking at it.
export function pauseOnHover(el, carousel) {
  if (!el) return;
  el.addEventListener("mouseenter", () => carousel.pause());
  el.addEventListener("mouseleave", () => carousel.resume());
}
