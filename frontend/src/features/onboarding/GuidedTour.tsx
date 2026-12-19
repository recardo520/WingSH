import { Toolbar } from "../../shared/patterns";
import { Button, LinkButton } from "../../shared/ui/Controls";
import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { useCoreDataStore } from "../../app/state/coreStore";
import { hasActiveDirtyGuards } from "../../app/state/stores/dirtyGuardStore";
import { selectHasBlockingModal, useOverlayStore } from "../../app/state/stores/overlayStore";
import { useNavigationStore, type MainView } from "../../app/state/stores/navigationStore";
import { hasOpenModal } from "../../shared/patterns/Modal";
import { useI18n } from "../../shared/i18n";
import { stepsFor, type TourStep } from "./content";
import { useOnboardingStore, type TourRequest } from "./onboardingStore";

type Rect = { left: number; top: number; width: number; height: number };
type Position = { left: number; top: number; target: Rect | null };
type ActiveTour = { request: TourRequest; view: MainView; sidebar: boolean; width: number; focus: HTMLElement | null };

function visibleTarget(name: string | undefined): HTMLElement | null {
  if (!name) return null;
  return Array.from(document.querySelectorAll<HTMLElement>(`[data-tour="${name}"]`)).find(element => {
    const rect = element.getBoundingClientRect();
    return element.getClientRects().length > 0 && rect.width > 0 && rect.height > 0 && getComputedStyle(element).visibility !== "hidden";
  }) ?? null;
}

// Measurement follows real layout, not screenshots, translated text or timers.
function useTourPosition(step: TourStep, card: RefObject<HTMLDivElement | null>): Position {
  const [position, setPosition] = useState<Position>({ left: 16, top: 16, target: null });
  useLayoutEffect(() => {
    let frame = 0;
    let observed: HTMLElement | null = null;
    const resize = new ResizeObserver(() => schedule());
    const measure = () => {
      const element = visibleTarget(step.target) ?? visibleTarget(step.fallback);
      if (element !== observed) {
        if (observed) resize.unobserve(observed);
        observed = element;
        if (element) resize.observe(element);
      }
      const margin = 16, gap = 16;
      const width = window.innerWidth, height = window.innerHeight;
      const cardWidth = card.current?.getBoundingClientRect().width ?? Math.min(400, width - margin * 2);
      const cardHeight = card.current?.getBoundingClientRect().height ?? 280;
      let target: Rect | null = null;
      if (element) {
        const rect = element.getBoundingClientRect();
        const left = Math.max(6, rect.left - 5), top = Math.max(6, rect.top - 5);
        const right = Math.min(width - 6, rect.right + 5), bottom = Math.min(height - 6, rect.bottom + 5);
        if (right > left && bottom > top) target = { left, top, width: right - left, height: bottom - top };
      }
      const clampX = (x: number) => Math.max(margin, Math.min(width - cardWidth - margin, x));
      const clampY = (y: number) => Math.max(margin, Math.min(height - cardHeight - margin, y));
      let left = clampX((width - cardWidth) / 2), top = clampY((height - cardHeight) / 2);
      if (target) {
        const candidates = [
          { left: target.left + target.width + gap, top: clampY(target.top) },
          { left: clampX(target.left), top: target.top + target.height + gap },
          { left: target.left - cardWidth - gap, top: clampY(target.top) },
          { left: clampX(target.left), top: target.top - cardHeight - gap },
        ];
        const fit = candidates.find(p => p.left >= margin && p.top >= margin && p.left + cardWidth <= width - margin && p.top + cardHeight <= height - margin);
        if (fit) { left = fit.left; top = fit.top; }
        else target = null; // In a tiny window, readable instructions take priority.
      }
      const next = { left, top, target };
      setPosition(previous => JSON.stringify(previous) === JSON.stringify(next) ? previous : next);
    };
    function schedule() {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(measure);
    }
    if (card.current) resize.observe(card.current);
    const mutation = new MutationObserver(schedule);
    mutation.observe(document.querySelector(".app-window") ?? document.body, { childList: true, subtree: true, attributes: true, attributeFilter: ["hidden", "class"] });
    window.addEventListener("resize", schedule);
    window.addEventListener("scroll", schedule, true);
    measure();
    return () => {
      cancelAnimationFrame(frame); resize.disconnect(); mutation.disconnect();
      window.removeEventListener("resize", schedule); window.removeEventListener("scroll", schedule, true);
    };
  }, [step, card]);
  return position;
}

function TourDialog({ tour, setSidebar, close }: { tour: ActiveTour; setSidebar: (open: boolean) => void; close: () => void }) {
  const { t, locale } = useI18n();
  const version = useOnboardingStore(s => s.status?.version ?? "");
  const persistenceError = useOnboardingStore(s => s.persistenceError);
  const [index, setIndex] = useState(0);
  const card = useRef<HTMLDivElement>(null);
  const steps = stepsFor(tour.request.kind, version);
  const step = steps[index];
  const last = index === steps.length - 1;
  const copy = (text: readonly [string, string]) => text[locale === "en" ? 1 : 0];
  const position = useTourPosition(step, card);

  useLayoutEffect(() => {
    // These are UI-only changes; no form is opened and no connection is made.
    useNavigationStore.getState().setMainView(step.view);
    if (step.sidebar) setSidebar(true);
  }, [step, setSidebar]);
  useEffect(() => { void useOnboardingStore.getState().markPresented(); }, []);

  return <Dialog.Root open onOpenChange={open => { if (!open) close(); }}>
    <Dialog.Portal>
      <Dialog.Overlay className={`tour-backdrop ${position.target ? "has-target" : ""}`} />
      {position.target && <div className="tour-spotlight" aria-hidden="true" style={position.target} />}
      <Dialog.Content ref={card} className="tour-card" aria-modal="true" aria-describedby="tour-description" style={{ left: position.left, top: position.top }}
        onOpenAutoFocus={event => { event.preventDefault(); card.current?.focus(); }}
        onCloseAutoFocus={event => event.preventDefault()}
        onPointerDownOutside={event => event.preventDefault()}
        onInteractOutside={event => event.preventDefault()}
        onEscapeKeyDown={event => {
          event.preventDefault();
          if (!event.isComposing && event.keyCode !== 229) close();
        }}
        onKeyDown={event => {
          if (event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229) return;
          if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
            event.preventDefault(); event.stopPropagation();
            setIndex(current => Math.max(0, Math.min(steps.length - 1, current + (event.key === "ArrowRight" ? 1 : -1))));
          }
        }}>
        <div className="tour-eyebrow">
          <span>{tour.request.kind === "intro" ? t("WingSH 使用引导", "WingSH quick tour") : t("本版本更新", "What's new")}{tour.request.kind === "release" && version ? ` · ${version}` : ""}</span>
          <LinkButton tone="subtle" onClick={close}>{t("跳过", "Skip")}</LinkButton>
        </div>
        <Dialog.Title className="tour-title" aria-live="polite">{copy(step.title)}</Dialog.Title>
        <Dialog.Description id="tour-description" className="tour-description">{copy(step.body)}</Dialog.Description>
        <p className="tour-note">{copy(step.note)}</p>
        {persistenceError && <p className="msg-warn tour-error" role="alert">{t("无法保存引导记录，下次启动可能再次出现：", "Could not save tour preferences; the tour may appear again on restart: ")}{persistenceError}</p>}
        <div className="tour-footer">
          <div className="tour-progress" aria-label={t("第 {current} 步，共 {total} 步", "Step {current} of {total}", { current: index + 1, total: steps.length })}>
            {steps.map((item, i) => <span key={item.id} className={i === index ? "active" : ""} aria-hidden="true" />)}
            <span className="tour-counter">{index + 1} / {steps.length}</span>
          </div>
          <Toolbar layout="inline">
            {index > 0 && <Button size="sm" onClick={() => setIndex(index - 1)}>{t("上一步", "Back")}</Button>}
            <Button variant="primary" size="sm" onClick={() => last ? close() : setIndex(index + 1)}>{last ? (tour.request.kind === "intro" ? t("开始使用", "Get started") : t("完成", "Done")) : t("下一步", "Next")}</Button>
          </Toolbar>
        </div>
      </Dialog.Content>
    </Dialog.Portal>
  </Dialog.Root>;
}

export function GuidedTour({ sidebarOpen, setSidebar }: { sidebarOpen: boolean; setSidebar: (open: boolean) => void }) {
  const online = useCoreDataStore(s => s.loaded && s.coreOnline);
  const snapshot = useCoreDataStore(s => s.snapshot);
  const request = useOnboardingStore(s => s.request);
  const blocking = useOverlayStore(selectHasBlockingModal);
  const currentView = useNavigationStore(s => s.mainView);
  const [active, setActive] = useState<ActiveTour | null>(null);
  const activeRef = useRef<ActiveTour | null>(null);
  const running = Boolean(snapshot?.jobs.some(job => job.state === "running" || job.state === "queued"));
  const attention = Boolean(snapshot && (snapshot.storage_error || snapshot.pending_approvals.length || snapshot.project_secrets?.requests?.length || snapshot.trust.length || snapshot.authentication?.length || snapshot.pending_workspace_requests?.length || snapshot.pending_connect_requests?.length || snapshot.pending_terminal_requests?.length));

  useEffect(() => { if (online) void useOnboardingStore.getState().initialize(); }, [online]);

  useEffect(() => {
    if (!request || active || !online) return;
    const tryStart = () => {
      if (activeRef.current || document.hidden || attention || blocking || hasOpenModal() || hasActiveDirtyGuards()) return;
      if (request.automatic && (running || currentView === "session" || document.activeElement?.matches("input, textarea, select, [contenteditable=true]"))) return;
      const tour = { request, view: useNavigationStore.getState().mainView, sidebar: sidebarOpen, width: window.innerWidth, focus: document.activeElement instanceof HTMLElement ? document.activeElement : null };
      activeRef.current = tour;
      setActive(tour);
    };
    tryStart();
    const mutation = new MutationObserver(tryStart);
    mutation.observe(document.body, { childList: true, subtree: true });
    document.addEventListener("visibilitychange", tryStart);
    document.addEventListener("focusin", tryStart);
    return () => { mutation.disconnect(); document.removeEventListener("visibilitychange", tryStart); document.removeEventListener("focusin", tryStart); };
  }, [request, active, online, attention, blocking, sidebarOpen, running, currentView]);

  useEffect(() => {
    if (!active) return;
    const yieldToTask = () => {
      const otherModal = Array.from(document.querySelectorAll<HTMLElement>('[role="dialog"][aria-modal="true"]')).some(element => !element.classList.contains("tour-card") && element.getClientRects().length > 0);
      if (!attention && !blocking && online && !otherModal) return;
      // Authentication and approval always win. Never refocus behind a new modal.
      activeRef.current = null;
      setActive(null);
      useOnboardingStore.getState().close();
    };
    yieldToTask();
    const observer = new MutationObserver(yieldToTask);
    observer.observe(document.body, { childList: true, subtree: true });
    return () => observer.disconnect();
  }, [active, attention, blocking, online]);

  const close = () => {
    const previous = activeRef.current;
    activeRef.current = null;
    setActive(null);
    useOnboardingStore.getState().close();
    if (previous) {
      useNavigationStore.getState().setMainView(previous.view);
      setSidebar(previous.sidebar && !(previous.width >= 960 && window.innerWidth < 960));
      requestAnimationFrame(() => {
        if (!hasOpenModal() && previous.focus?.isConnected) previous.focus.focus();
      });
    }
  };
  return active && !attention && !blocking && online ? <TourDialog tour={active} setSidebar={setSidebar} close={close} /> : null;
}
