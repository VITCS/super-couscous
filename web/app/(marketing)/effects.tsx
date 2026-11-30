"use client";

import { useEffect } from "react";

// Wires up the marketing page's interactions (menus, tabs, carousel, counters,
// reveal-on-scroll) and sends its forms to the Go API.
export default function MarketingEffects() {
  useEffect(() => {
    const $ = <T extends Element = HTMLElement>(s: string, el: ParentNode = document) => el.querySelector<T>(s as string) as T | null;
    const $$ = <T extends Element = HTMLElement>(s: string, el: ParentNode = document) => Array.from(el.querySelectorAll<T>(s as string));
    const cleanups: Array<() => void> = [];
    const on = (el: EventTarget | null, ev: string, fn: EventListener, opts?: AddEventListenerOptions) => {
      if (!el) return;
      el.addEventListener(ev, fn, opts);
      cleanups.push(() => el.removeEventListener(ev, fn, opts));
    };

    const toastEl = $("#toast");
    let toastTimer: ReturnType<typeof setTimeout>;
    const toast = (msg: string) => {
      if (!toastEl) return;
      toastEl.textContent = msg;
      toastEl.classList.add("is-show");
      clearTimeout(toastTimer);
      toastTimer = setTimeout(() => toastEl.classList.remove("is-show"), 2800);
    };

    // Sticky nav shadow
    const nav = $("#nav");
    const onScroll = () => nav?.classList.toggle("is-scrolled", window.scrollY > 60);
    on(window, "scroll", onScroll, { passive: true });
    onScroll();

    // Dropdowns
    const items = $$(".nav__item.has-dd");
    const closeAll = (except?: Element) => items.forEach((i) => i !== except && i.classList.remove("is-open"));
    const desktop = () => window.matchMedia("(min-width: 1081px)").matches;
    items.forEach((item) => {
      const btn = $(".nav__link", item);
      on(btn, "click", (e) => {
        e.stopPropagation();
        const open = !item.classList.contains("is-open");
        closeAll(item);
        item.classList.toggle("is-open", open);
        btn?.setAttribute("aria-expanded", String(open));
      });
      on(item, "mouseenter", () => { if (desktop()) { closeAll(item); item.classList.add("is-open"); } });
      on(item, "mouseleave", () => { if (desktop()) item.classList.remove("is-open"); });
    });
    on(document, "click", () => closeAll());
    on(document, "keydown", (e) => { if ((e as KeyboardEvent).key === "Escape") closeAll(); });

    const burger = $(".nav__burger");
    on(burger, "click", () => {
      const open = nav?.classList.toggle("is-mobile-open") ?? false;
      burger?.setAttribute("aria-expanded", String(open));
    });

    // Tab groups
    const tabState: Record<string, number> = {};
    const timers: Record<string, ReturnType<typeof setInterval>> = {};
    const activate = (key: string, idx: number) => {
      $$(`[data-tabs="${key}"] [data-tab]`).forEach((t, i) => {
        t.classList.toggle("is-active", i === idx);
        t.setAttribute("aria-selected", String(i === idx));
      });
      $$(`[data-panels="${key}"] > .panel`).forEach((p, i) => p.classList.toggle("is-active", i === idx));
      tabState[key] = idx;
    };
    $$("[data-tabs]").forEach((group) => {
      const key = (group as HTMLElement).dataset.tabs!;
      $$("[data-tab]", group).forEach((t) =>
        on(t, "click", () => { activate(key, Number((t as HTMLElement).dataset.tab)); clearInterval(timers[key]); }),
      );
      activate(key, 0);
    });
    const aiCount = $$('[data-tabs="ai"] [data-tab]').length;
    timers.ai = setInterval(() => activate("ai", (tabState.ai + 1) % aiCount), 6000);

    // Carousel
    const track = $(".carousel__track");
    const slideBtns = $$("[data-slide]");
    let slide = 0;
    const go = (i: number) => {
      slide = (i + slideBtns.length) % slideBtns.length;
      if (track) track.style.transform = `translateX(-${slide * 100}%)`;
      slideBtns.forEach((b, j) => b.classList.toggle("is-active", j === slide));
    };
    const carouselTimer = setInterval(() => go(slide + 1), 7000);
    slideBtns.forEach((b) => on(b, "click", () => { go(Number((b as HTMLElement).dataset.slide)); clearInterval(carouselTimer); }));

    // Counters + reveal
    const animateCount = (el: HTMLElement) => {
      const raw = el.dataset.count || "0";
      const target = parseFloat(raw);
      const decimals = (raw.split(".")[1] || "").length;
      const suffix = el.dataset.suffix || "";
      const start = performance.now();
      const step = (now: number) => {
        const t = Math.min(1, (now - start) / 1400);
        el.textContent = (target * (1 - Math.pow(1 - t, 3))).toFixed(decimals) + suffix;
        if (t < 1) requestAnimationFrame(step);
      };
      requestAnimationFrame(step);
    };
    const io = new IntersectionObserver((entries) => {
      entries.forEach((e) => {
        if (!e.isIntersecting) return;
        e.target.classList.add("is-in");
        if ((e.target as HTMLElement).dataset.count) animateCount(e.target as HTMLElement);
        io.unobserve(e.target);
      });
    }, { threshold: 0.15 });
    $$(".reveal, [data-count]").forEach((el) => io.observe(el));

    // Forms -> Go API
    const post = async (kind: string, data: Record<string, string>) => {
      const res = await fetch(`/api/leads/${kind}`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(data),
      });
      if (!res.ok) {
        const body = await res.json().catch(() => ({}));
        throw new Error(body.error || "Something went wrong. Please try again.");
      }
    };
    $$<HTMLFormElement>("form[data-form]").forEach((form) => {
      on(form, "submit", async (e) => {
        e.preventDefault();
        if (!form.checkValidity()) { form.reportValidity(); return; }
        const kind = form.dataset.form;
        try {
          if (kind === "demo") {
            const fd = new FormData(form);
            const data: Record<string, string> = {};
            fd.forEach((v, k) => { data[k] = String(v); });
            await post("demo", data);
            const first = (data.first || "").replace(/[<>&"]/g, "");
            form.innerHTML = `<div class="form-success"><h3>Thanks, ${first}!</h3><p class="muted">We’ll email you within one business day to pick a time.</p></div>`;
            return;
          }
          if (kind === "hero") {
            const email = (form.querySelector("input") as HTMLInputElement).value;
            const demoEmail = document.querySelector<HTMLInputElement>('.demo-form [name="email"]');
            if (demoEmail) demoEmail.value = email;
            document.getElementById("contact")?.scrollIntoView({ behavior: "smooth" });
            toast("Almost there — a few more details and you’re booked");
            return;
          }
          const email = (form.querySelector("input") as HTMLInputElement).value;
          await post("newsletter", { email });
          form.reset();
          toast("Subscribed! Watch your inbox.");
        } catch (err) {
          toast((err as Error).message);
        }
      });
    });

    $$("[data-toast]").forEach((b) => on(b, "click", () => toast((b as HTMLElement).dataset.toast || "")));
    on($(".cookie"), "click", () => toast("BugSentry only uses essential cookies on this site."));

    return () => {
      cleanups.forEach((c) => c());
      Object.values(timers).forEach(clearInterval);
      clearInterval(carouselTimer);
      io.disconnect();
    };
  }, []);

  return null;
}
