/* The Bold Commander tour. Every scroll position maps to one picture: nothing plays on its own. */
const $ = (selector, root = document) => root.querySelector(selector);
const $$ = (selector, root = document) => [...root.querySelectorAll(selector)];
const clamp = (value, low = 0, high = 1) => Math.min(high, Math.max(low, value));

// The size of a screen in terminal cells; the boxes of changed cells are measured in these.
const ROWS = 32;
const COLS = 112;

const html = document.documentElement;
const calm = matchMedia("(prefers-reduced-motion: reduce)");
const hero = $(".hero");
const spin = $(".patch .spin");
const headings = $$("[data-in]");
const roles = $(".roles");
const strip = $(".strip");
const cards = $$(".role");
const themes = $(".themes-section");
const themeShots = $$("[data-theme-shot]");
const picks = $$("[data-pick]");
const index = $(".index");
const lines = $$(".dos li");
const meter = $(".meter");
const stops = $$("[data-here]");
const keys = $$("[data-nav]");

const chapters = $$("[data-chapter]").map((section) => {
  const steps = $$(".step", section).map((node) => ({ node, frames: node.dataset.step.split(" ").map(Number), key: $("kbd", node).textContent }));
  return {
    section,
    steps,
    total: steps.at(-1).frames.at(-1) + 1,
    boxes: JSON.parse(section.dataset.boxes), // per frame: the cells it changed, as x0, y0, x1, y1
    term: $(".term", section),
    cam: $(".cam", section),
    under: $('[data-lay="a"] img', section),
    over: $('[data-lay="b"]', section),
    scan: $(".scan", section),
    key: $("[data-key]", section),
    count: $("[data-count]", section),
    gauge: $(".gauge i", section),
    at: -1,
  };
});

/* Screenshots: one tall image per chapter and theme, its frames stacked from top to bottom. */
let theme = "minimal-dark";
let warmed = "";
const source = (name) => `shots/${name}-${theme}.webp`;
// The tall images load one after another once the page stands, so that a jump finds them ready.
const warm = async () => {
  if (warmed === theme || navigator.connection?.saveData || !html.classList.contains("scrolly")) return;
  const mine = (warmed = theme);
  for (const name of [...chapters.map(({ section }) => section.id), "roles"]) {
    if (warmed !== mine) return;
    const image = new Image();
    image.src = source(name);
    await image.decode().catch(() => {});
  }
};
for (const pick of picks) {
  pick.addEventListener("click", () => {
    theme = pick.dataset.pick;
    for (const image of $$("[data-strip]")) image.src = source(image.dataset.strip);
    for (const other of picks) other.setAttribute("aria-pressed", String(other === pick));
    for (const shot of themeShots) shot.classList.toggle("picked", shot.dataset.themeShot === theme);
    if (warmed) warm();
  });
}

/* A click on a theme shows it: on a wide screen by jumping to the scroll position where its
   screenshot is the one in view, on a phone (where the section has no scroll of its own) by
   holding it until the section is out of view. */
const THEMES_FROM = 0.08; // how far into the section's scroll the first theme starts to give way
const THEMES_OVER = 0.84; // and how much of that scroll the change from first to last takes
let held = -1;
let wiping = 0;
const show = (i) => {
  if (!html.classList.contains("scrolly")) return;
  themes.classList.add("jump"); // one quick wipe instead of the scroll-driven one
  clearTimeout(wiping);
  wiping = setTimeout(() => themes.classList.remove("jump"), 450);
  if (innerWidth <= 900) held = i;
  else {
    const box = themes.getBoundingClientRect();
    const through = THEMES_FROM + (THEMES_OVER * i) / (themeShots.length - 1);
    scrollTo({ top: scrollY + box.top + through * (box.height - innerHeight), behavior: "instant" });
  }
  queue();
};
picks.forEach((pick, i) => pick.addEventListener("click", () => show(i)));

/* One chapter: find the step under the reading line, then the frame within it, and repaint what
   that frame changed row by row, the way a terminal does. */
const play = (chapter, view, small) => {
  const { steps, total, boxes, term, cam, under, over, scan, key, count, gauge } = chapter;
  const line = view * (small ? 0.72 : 0.62);
  const tops = steps.map(({ node }) => node.getBoundingClientRect());
  const step = Math.max(0, tops.findLastIndex(({ top }) => top <= line));
  const progress = clamp((line - tops[step].top) / tops[step].height);
  const { frames } = steps[step];
  const slot = progress * frames.length;
  const place = Math.min(frames.length - 1, Math.floor(slot));
  const frame = frames[place];
  const [x0, y0, x1, y1] = boxes[frame];
  const wiped = frame === 0 ? 1 : clamp((slot - place) / (frames.length > 1 ? 0.45 : 0.3));

  under.style.setProperty("--i", Math.max(0, frame - 1));
  over.firstElementChild.style.setProperty("--i", frame);
  const rows = Math.round((y1 - y0) * wiped);
  if (wiped >= 1) {
    over.style.clipPath = "none";
    scan.style.opacity = 0;
  } else {
    const percent = (part, whole) => `${((part / whole) * 100).toFixed(2)}%`;
    over.style.clipPath = `inset(${percent(y0, ROWS)} ${percent(COLS - x1, COLS)} ${percent(ROWS - y0 - rows, ROWS)} ${percent(x0, COLS)})`;
    Object.assign(scan.style, { opacity: rows ? 1 : 0, top: percent(y0 + rows, ROWS), left: percent(x0, COLS), width: percent(x1 - x0, COLS) });
  }

  // The camera leans in on what changed; on a phone it comes close enough to read.
  const wide = (x1 - x0) / COLS;
  const tall = (y1 - y0) / ROWS;
  const ratio = (term.clientHeight / Math.max(1, term.clientWidth)) * (1017 / 576);
  const zoom = small ? Math.max(clamp(0.98 / wide, 1.75, 2.3), ratio) : wide < 0.8 && tall < 0.9 ? 1.09 : 1;
  const seen = COLS / zoom; // columns in view: a wider box is read from its left edge
  const x = (small && x1 - x0 > seen ? x0 + seen / 2 - 1 : (x0 + x1) / 2) / COLS;
  const y = (y0 + (small ? Math.min(y1, y0 + 18) : y1)) / 2 / ROWS;
  const moveX = clamp(0.5 - x * zoom, 1 - zoom, 0) * 100;
  const moveY = clamp(ratio * 0.5 - y * zoom, Math.min(0, ratio - zoom), 0) * 100;
  cam.style.height = `${100 / ratio}%`;
  cam.style.transform = `translate(${moveX.toFixed(2)}%, ${moveY.toFixed(2)}%) scale(${zoom.toFixed(3)})`;

  if (chapter.at !== step) {
    chapter.at = step;
    steps.forEach(({ node }, i) => node.classList.toggle("on", i === step));
    key.textContent = steps[step].key;
    count.textContent = `${step + 1}/${steps.length}`;
    key.classList.remove("press");
    void key.offsetWidth; // restarts the key press
    key.classList.add("press");
  }
  gauge.style.width = `${Math.round(((step + progress) / steps.length) * 100)}%`;
};

const draw = () => {
  const view = innerHeight;
  const small = innerWidth <= 900;
  const through = (node) => { const box = node.getBoundingClientRect(); return clamp(-box.top / Math.max(1, box.height - view)); };
  const near = (node) => { const box = node.getBoundingClientRect(); return box.bottom > -view && box.top < 2 * view; };

  const opened = through(hero);
  hero.style.setProperty("--open", (1 - (1 - clamp((opened - 0.06) / 0.6)) ** 2).toFixed(4));
  spin.style.transform = `rotate(${(opened * 240).toFixed(1)}deg)`;
  for (const heading of headings) if (heading.getBoundingClientRect().top < view * 0.86) heading.classList.add("on");
  for (const chapter of chapters) if (near(chapter.section)) play(chapter, view, small);

  if (!small && near(roles)) {
    const along = clamp((through(roles) - 0.06) / 0.88) * (cards.length - 1);
    const card = Math.floor(along);
    const ease = clamp((along - card - 0.3) / 0.4);
    const position = card + ease * ease * (3 - 2 * ease);
    strip.style.transform = `translateX(${(-position * (cards[1].offsetLeft - cards[0].offsetLeft)).toFixed(1)}px)`;
    cards.forEach((node, i) => node.classList.toggle("on", Math.round(position) === i));
  }

  if (near(themes)) {
    const last = themeShots.length - 1;
    const box = themes.getBoundingClientRect();
    if (!small || box.bottom < 0 || box.top > view) held = -1;
    const along = held >= 0 ? held : (small ? clamp((view * 0.75 - box.top) / box.height) : clamp((through(themes) - THEMES_FROM) / THEMES_OVER)) * last;
    themeShots.forEach((shot, i) => {
      const shown = i ? clamp((along - i + 0.75) / 0.5) : 1;
      shot.style.clipPath = `inset(0 ${((1 - Math.round(shown * COLS) / COLS) * 100).toFixed(2)}% 0 0)`;
    });
    picks.forEach((pick, i) => pick.classList.toggle("now", Math.round(along) === i));
  }

  if (near(index)) {
    const box = index.getBoundingClientRect();
    const on = Math.floor(clamp((view * 0.8 - box.top) / (box.height + view * 0.1), 0, 0.999) * lines.length);
    lines.forEach((node, i) => node.classList.toggle("on", i === on));
  }

  meter.style.transform = `scaleX(${clamp(scrollY / Math.max(1, html.scrollHeight - view)).toFixed(4)})`;
  const here = stops.findLast((node) => node.getBoundingClientRect().top < view * 0.5)?.dataset.here;
  for (const link of keys) {
    if (link.dataset.nav === here) link.setAttribute("aria-current", "true");
    else link.removeAttribute("aria-current");
  }
};

let frame = 0;
const queue = () => { frame ||= requestAnimationFrame(() => { frame = 0; if (html.classList.contains("scrolly")) draw(); }); };
const measure = () => {
  html.classList.toggle("scrolly", !calm.matches && innerHeight >= 420 && innerHeight <= 2600);
  queue();
};
addEventListener("scroll", queue, { passive: true });
addEventListener("resize", measure);
calm.addEventListener("change", measure);
measure();
if (document.readyState === "complete") warm();
else addEventListener("load", warm);

// Marks the downloads for the visitor's own system.
const platform = `${navigator.userAgentData?.platform ?? navigator.platform} ${navigator.userAgent}`.toLowerCase();
const phone = /android|iphone|ipad/.test(platform);
const system = phone ? "" : /win/.test(platform) ? "windows" : /mac/.test(platform) ? "macos" : /linux/.test(platform) ? "linux" : "";
$(`[data-system="${system}"]`)?.classList.add("yours");
