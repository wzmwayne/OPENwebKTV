/* noll-ui behaviours — optional. No dependencies, no init call, ~1.5 kB.

   Everything is driven by data attributes and delegated listeners, so it
   works with server-rendered HTML, with any framework, and with markup that
   arrives later. Without this file the CSS still works on its own: every
   state is a data-state attribute your own code can set.

     <button data-open="my-dialog">Open</button>
     <dialog id="my-dialog">... <button data-close>Close</button></dialog>
     <div class="mdst-tabs">... tabs flip themselves on click
     <div class="mdst-banner">... <button data-dismiss>Hide</button>
 */
(() => {
  const TABS = ".mdst-tabs";
  const TAB = ".mdst-tabs__tab";
  const PANEL = ".mdst-tabs__panel";

  function selectTab(tab) {
    if (tab.hasAttribute("data-disabled")) return;
    const group = tab.closest(TABS);
    if (!group) return;
    const tabs = Array.prototype.slice.call(group.querySelectorAll(TAB));
    const panels = Array.prototype.slice.call(group.querySelectorAll(PANEL));
    const index = tabs.indexOf(tab);
    tabs.forEach((t, i) => {
      const on = i === index;
      t.dataset.state = on ? "active" : "inactive";
      t.setAttribute("aria-selected", on ? "true" : "false");
      t.tabIndex = on ? 0 : -1;
      if (panels[i]) panels[i].dataset.state = on ? "active" : "inactive";
    });
  }

  function open(id) {
    const el = id && document.getElementById(id);
    if (!el) return;
    if (el.showModal) el.showModal();
    else if (el.showPopover) el.showPopover();
    else el.setAttribute("open", "");
  }

  document.addEventListener("click", (event) => {
    const target = event.target;
    if (!target || !target.closest) return;

    const tab = target.closest(TAB);
    if (tab) {
      selectTab(tab);
      return;
    }

    const opener = target.closest("[data-open]");
    if (opener) {
      open(opener.getAttribute("data-open"));
      return;
    }

    const closer = target.closest("[data-close]");
    if (closer) {
      const panel = closer.closest("dialog, [popover]");
      if (panel && panel.close) panel.close();
      else if (panel) panel.hidePopover && panel.hidePopover();
      return;
    }

    const dismiss = target.closest("[data-dismiss]");
    if (dismiss) {
      const banner = dismiss.closest(".mdst-banner");
      if (banner) banner.dataset.state = "hidden";
    }
  });

  // Arrow keys move between tabs; Escape closes an open drawer
  document.addEventListener("keydown", (event) => {
    const tab = event.target && event.target.closest && event.target.closest(TAB);
    if (tab && (event.key === "ArrowRight" || event.key === "ArrowLeft")) {
      const group = tab.closest(TABS);
      const tabs = Array.prototype.slice.call(group.querySelectorAll(TAB));
      const step = event.key === "ArrowRight" ? 1 : -1;
      const next = tabs[(tabs.indexOf(tab) + step + tabs.length) % tabs.length];
      if (next) {
        selectTab(next);
        next.focus();
      }
      event.preventDefault();
      return;
    }

    if (event.key === "Escape") {
      document.querySelectorAll(".mdst-drawer[open]").forEach((drawer) => drawer.close());
    }
  });
})();
