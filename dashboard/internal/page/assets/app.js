// Refreshes the page content every 10 seconds and shows times in the time zone of the browser.
// Without this script the page reloads by itself and shows UTC.
(() => {
  "use strict";
  const interval = 10000;
  // An answer that takes longer than this is reported as missing.
  const patience = 8000;
  let running = null;

  const clock = (value, seconds) => {
    const options = { hour: "2-digit", minute: "2-digit", hourCycle: "h23" };
    if (seconds) options.second = "2-digit";
    return new Date(value).toLocaleTimeString([], options);
  };

  const localize = (root) => {
    root.querySelectorAll("[data-clock]").forEach((node) => {
      const value = node.getAttribute("datetime") || node.dataset.time;
      const text = clock(value, node.dataset.clock === "seconds");
      // The first line of a tooltip is its time. The other lines stay.
      const lines = node.textContent.split("\n");
      lines[0] = text;
      node.textContent = lines.join("\n");
    });
  };

  // A link is matched by its address and by its place among the links with that address,
  // so the keyboard focus stays on the same link.
  const keepFocus = (section, change) => {
    const active = section.contains(document.activeElement) ? document.activeElement : null;
    const alike = () => {
      const name = active.hasAttribute("href") ? "href" : "aria-label";
      const value = active.getAttribute(name);
      return [...section.querySelectorAll("a, [tabindex]")].filter((node) => node.getAttribute(name) === value);
    };
    const place = active ? alike().indexOf(active) : -1;
    const scrolled = [...section.querySelectorAll(".table-wrap")].map((node) => node.scrollLeft);
    change();
    section.querySelectorAll(".table-wrap").forEach((node, i) => {
      node.scrollLeft = scrolled[i] || 0;
    });
    if (!active) return;
    const next = alike();
    if (next.length) next[Math.min(Math.max(place, 0), next.length - 1)].focus({ preventScroll: true });
  };

  const refresh = async () => {
    if (running) running.abort();
    const turn = new AbortController();
    running = turn;
    const timer = setTimeout(() => turn.abort(), patience);
    const offline = document.getElementById("offline");
    try {
      const answer = await fetch(location.href, { cache: "no-store", signal: turn.signal });
      if (!answer.ok) throw new Error(answer.statusText);
      const page = new DOMParser().parseFromString(await answer.text(), "text/html");
      if (turn !== running) return;
      const style = (root) => root.querySelector('link[rel="stylesheet"]').getAttribute("href");
      if (style(page) !== style(document)) {
        // The dashboard was updated. Its new content needs the new style and script.
        location.reload();
        return;
      }
      localize(page);
      document.title = page.title;
      document.querySelectorAll("[data-live]").forEach((section) => {
        const fresh = page.getElementById(section.id);
        if (!fresh || fresh.innerHTML === section.innerHTML) return;
        keepFocus(section, () => section.replaceChildren(...fresh.childNodes));
      });
      offline.hidden = true;
    } catch {
      if (turn === running) offline.hidden = false;
    } finally {
      clearTimeout(timer);
      if (turn === running) running = null;
    }
  };

  const selecting = () => {
    const selection = getSelection();
    return selection && !selection.isCollapsed;
  };

  setInterval(() => {
    if (!running && !document.hidden && !selecting()) refresh();
  }, interval);
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) refresh();
  });

  const search = document.querySelector("form.search");
  if (search) {
    let wait;
    search.addEventListener("input", () => {
      clearTimeout(wait);
      wait = setTimeout(() => {
        const query = new URLSearchParams(new FormData(search));
        [...query].forEach(([key, value]) => value || query.delete(key));
        const text = query.toString();
        history.replaceState(null, "", location.pathname + (text ? "?" + text : ""));
        refresh();
      }, 200);
    });
  }

  localize(document);
})();
