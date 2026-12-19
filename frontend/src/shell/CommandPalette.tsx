import { ButtonBase, Input } from "../shared/ui/Controls";
import { useApprovalQueue } from "../app/state/approvalQueue";
import { useCallback, useContext, useEffect, useId, useMemo, useRef, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import {
  connectionForHost,
  connectionLabel,
  formatAICaller,
  terminalControlStatus,
  type Host,
  type TerminalView,
} from "../api";
import { Icon, type IconName } from "../shared/ui/Icon";
import { ModalBannerContext } from "../shared/patterns/Modal";
import { useI18n } from "../shared/i18n";
import {
  formatTerminalLabel,
  useCoreActions,
  useCoreDataStore,
  usePreferencesStore,
  useTerminalNamesStore,
} from "../app/state/coreStore";
import {
  useActiveHost,
  useNavigationStore,
  useSessionActions,
  useSessionsStore,
} from "../app/state/tabsStore";

interface PaletteCommand {
  id: string;
  group: string;
  title: string;
  subtitle?: string;
  badge?: string;
  badgeTone?: "live" | "warn" | "muted";
  icon: IconName;
  keywords: string;
  run: () => void;
}

export function CommandPalette({
  close,
  onAddHost,
  onAddViaJump,
  onOpenWorkspaces,
  onToggleSidebar,
}: {
  close: () => void;
  onAddHost: () => void;
  onAddViaJump: (jumpHost: Host) => void;
  onOpenWorkspaces: (mode: "new" | "edit", workspaceId?: string) => void;
  onToggleSidebar: () => void;
}) {
  const pending = useApprovalQueue();
  const openApproval = useNavigationStore(s => s.openApproval);
  const snapshot = useCoreDataStore((s) => s.snapshot);
  const terminals = useCoreDataStore((s) => s.terminals);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const activeWorkspaceId = usePreferencesStore((s) => s.activeWorkspaceId);
  const setActiveWorkspaceId = usePreferencesStore((s) => s.setActiveWorkspaceId);
  const themeMode = usePreferencesStore((s) => s.themeMode);
  const setThemeMode = usePreferencesStore((s) => s.setThemeMode);
  const { t, languageMode, setLanguageMode } = useI18n();
  const { connectHost, refresh } = useCoreActions();
  const terminalNames = useTerminalNamesStore((s) => s.names);
  const getTerminalLabel = useCallback(
    (t: TerminalView) => formatTerminalLabel(t, terminalNames[t.id]),
    [terminalNames],
  );
  const activeHost = useActiveHost();
  const openLibrary = useNavigationStore((s) => s.openLibrary);
  const openHistory = useNavigationStore((s) => s.openHistory);
  const openHostTasks = useNavigationStore((s) => s.openHostTasks);
  const openPrivacy = useNavigationStore((s) => s.openPrivacy);
  const openAISetup = useNavigationStore((s) => s.openAISetup);
  const setDockMode = useNavigationStore((s) => s.setDockMode);
  const toggleDock = useNavigationStore((s) => s.toggleDock);
  const focusTerminal = useSessionsStore((s) => s.focusTerminal);
  const { openNewTerminal, focusOrOpenHost } = useSessionActions();

  const [query, setQuery] = useState("");
  const [activeIndex, setActiveIndex] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const listId = useId();
  const listRef = useRef<HTMLDivElement>(null);
  const modalBanner = useContext(ModalBannerContext);

  const items = useMemo<PaletteCommand[]>(() => {
    const commands: PaletteCommand[] = [];
    const hosts = snapshot?.hosts ?? [];
    const connections = snapshot?.connections ?? [];

    for (const item of pending) {
      const caller = formatAICaller(item.request.caller);
      commands.push({
        id: "approval:" + item.key,
        group: t("待审批", "Pending approvals"),
        title: item.title,
        subtitle: item.kind === "workspace" ? item.subtitle : item.subtitle + " · " + caller,
        badge: t("待审批", "Pending"),
        badgeTone: "warn",
        icon: "approval",
        keywords: `${item.kind === "job" ? item.request.idempotency_key : item.kind} ${item.request.caller} 审批 pending approval`,
        run: () => {
          close();
          openApproval(item.key);
        },
      });
    }

    for (const tItem of terminals) {
      if (tItem.state !== "ready") continue;
      if (!tItem.created_by_ai && tItem.input_owner !== "ai" && !tItem.read_allowed) continue;
      const h = hostMap.get(tItem.host_id);
      const label = getTerminalLabel(tItem);
      const status = terminalControlStatus(tItem, h?.policy);
      commands.push({
        id: `aiterm:${tItem.id}`,
        group: t("AI 交互终端", "AI terminals"),
        title: `${h?.name ?? tItem.host_id} · ${label}`,
        subtitle: status.description,
        badge: status.label,
        badgeTone: status.tone,
        icon: "terminal",
        keywords: `ai 终端 terminal ${label} ${h?.name ?? ""} ${tItem.id}`,
        run: () => {
          close();
          focusTerminal(tItem.id);
        },
      });
    }

    for (const h of hosts) {
      const state = connectionForHost(connections, h.id)?.state ?? "closed";
      commands.push({
        id: `focus:${h.id}`,
        group: t("主机终端", "Hosts & terminals"),
        title: h.name,
        subtitle: `${h.user}@${h.address}:${h.port}`,
        badge: connectionLabel(state),
        badgeTone:
          state === "ready"
            ? "live"
            : state === "connecting" || state === "awaiting_user_action"
              ? "warn"
              : "muted",
        icon: "terminal",
        keywords: `${h.name} ${h.user} ${h.address} ${h.port} host 主机 终端 terminal pty shell`,
        run: () => {
          close();
          focusOrOpenHost(h);
        },
      });
    }

    for (const h of hosts) {
      const state = connectionForHost(connections, h.id)?.state ?? "closed";
      if (state === "ready") {
        commands.push({
          id: `new-term:${h.id}`,
          group: t("新建终端标签", "New terminal"),
          title: t("新建终端 · {name}", "New terminal · {name}", { name: h.name }),
          subtitle: `${h.user}@${h.address}:${h.port}`,
          icon: "plus",
          keywords: `新建 终端 new terminal ${h.name} ${h.address}`,
          run: () => {
            close();
            void openNewTerminal(h);
          },
        });
      }
    }

    for (const h of hosts) {
      commands.push({
        id: `jobs:${h.id}`,
        group: t("AI 任务", "AI jobs"),
        title: t("AI 任务 · {name}", "AI jobs · {name}", { name: h.name }),
        subtitle: t(
          "在「任务与回放」查看 {name} 的实时输出与历史记录",
          "View live output and history for {name} in Jobs & Replay",
          { name: h.name },
        ),
        icon: "clock",
        keywords: `AI任务 任务流 任务历史 jobs output ${h.name} ${h.address}`,
        run: () => {
          close();
          openHostTasks(h.id);
        },
      });
    }

    for (const h of hosts) {
      const state = connectionForHost(connections, h.id)?.state ?? "closed";
      if (state !== "ready" && state !== "connecting") {
        commands.push({
          id: `connect:${h.id}`,
          group: t("快速连接", "Quick connect"),
          title: t("连接 {name}", "Connect to {name}", { name: h.name }),
          subtitle: `${h.user}@${h.address}:${h.port}`,
          icon: "connect",
          keywords: `连接 connect ${h.name} ${h.address} ${h.user}`,
          run: () => {
            close();
            void connectHost(h, { autoOpenTerminal: true });
          },
        });
      }
    }

    if (activeHost && !activeHost.jump_host_id && !activeHost.proxy_version) {
      commands.push({
        id: `add-via:${activeHost.id}`,
        group: t("当前主机操作", "Current host"),
        title: t("通过「{name}」添加目标主机", "Add target host via \"{name}\"", { name: activeHost.name }),
        subtitle: t(
          "以此主机作为单级跳板，添加后方内网主机",
          "Use this host as a single-hop jump host for an internal server",
        ),
        icon: "plus",
        keywords: `跳板 添加 目标 jump bastion ${activeHost.name}`,
        run: () => {
          close();
          onAddViaJump(activeHost);
        },
      });
    }

    if (activeHost) {
      commands.push({
        id: `ops:${activeHost.id}`,
        group: t("当前主机操作", "Current host"),
        title: t("连接与授权 · {name}", "Connections & grants · {name}", { name: activeHost.name }),
        subtitle: t(
          "在右侧检查器管理 SSH 连接与限时免确认",
          "Manage SSH connections and temporary approval grants in the inspector",
        ),
        icon: "connect",
        keywords: `连接 授权 免确认 检查器 grant connections ${activeHost.name}`,
        run: () => {
          close();
          setDockMode("inspector");
        },
      });
    }

    if ((snapshot?.workspaces?.length ?? 0) > 0) {
      commands.push({
        id: "ws:all",
        group: t("项目", "Workspaces"),
        title: t("切换到全部主机", "Switch to all hosts"),
        subtitle: t("显示全部 {n} 台主机", "Show all {n} hosts", { n: hosts.length }),
        badge: activeWorkspaceId === "" ? t("当前", "Active") : undefined,
        badgeTone: "live",
        icon: "grid",
        keywords: "全部主机 工作区 项目 all workspace",
        run: () => {
          close();
          setActiveWorkspaceId("");
        },
      });
      for (const ws of snapshot?.workspaces ?? []) {
        commands.push({
          id: `ws:${ws.id}`,
          group: t("项目", "Workspaces"),
          title: t("切换项目 · {name}", "Switch workspace · {name}", { name: ws.name }),
          subtitle: ws.local_path
            ? t("{n} 台主机 · {path}", "{n} hosts · {path}", { n: ws.host_ids.length, path: ws.local_path })
            : t("{n} 台主机", "{n} hosts", { n: ws.host_ids.length }),
          badge: activeWorkspaceId === ws.id ? t("当前", "Active") : undefined,
          badgeTone: "live",
          icon: "folder",
          keywords: `项目 工作区 workspace ${ws.name} ${ws.local_path ?? ""}`,
          run: () => {
            close();
            setActiveWorkspaceId(ws.id);
          },
        });
      }
    }

    commands.push(
      {
        id: "action:new-workspace",
        group: t("项目", "Workspaces"),
        title: t("新建项目", "New workspace"),
        subtitle: t(
          "创建项目分组并绑定本地目录供 AI 自动识别",
          "Group hosts and link a local folder for automatic AI detection",
        ),
        icon: "plus",
        keywords: "新建 项目 工作区 new workspace",
        run: () => {
          close();
          onOpenWorkspaces("new");
        },
      },
      {
        id: "action:manage-workspaces",
        group: t("项目", "Workspaces"),
        title: t("管理项目", "Manage workspaces"),
        subtitle: t("编辑项目绑定目录与关联主机", "Edit linked folders and assigned hosts"),
        icon: "folder",
        keywords: "管理 项目 工作区 workspace 分组",
        run: () => {
          close();
          onOpenWorkspaces("edit");
        },
      },
    );

    commands.push(
      {
        id: "action:new-host",
        group: t("常用操作", "Actions"),
        title: t("新建主机", "New host"),
        subtitle: t("添加新的 SSH 服务器配置", "Add a new SSH server configuration"),
        icon: "plus",
        keywords: "新建 添加 主机 new add host",
        run: () => {
          close();
          onAddHost();
        },
      },
      {
        id: "action:toggle-sidebar",
        group: t("常用操作", "Actions"),
        title: t("切换左侧栏显示", "Toggle sidebar"),
        icon: "panel",
        keywords: "侧栏 折叠 展开 sidebar toggle",
        run: () => {
          close();
          onToggleSidebar();
        },
      },
      {
        id: "action:refresh",
        group: t("常用操作", "Actions"),
        title: t("刷新状态", "Refresh state"),
        icon: "refresh",
        keywords: "刷新 refresh sync",
        run: () => {
          close();
          void refresh();
        },
      },
      {
        id: "action:approvals",
        group: t("面板与导航", "Navigation"),
        title: t("打开 AI 审批抽屉", "Open AI approvals drawer"),
        subtitle: pending.length
          ? t("{n} 项申请待审批", "{n} pending approvals", { n: pending.length })
          : t("在右侧打开 AI 审批抽屉", "Open the AI approval drawer on the right"),
        icon: "approval",
        keywords: "审批 待审批 approvals dock",
        run: () => {
          close();
          setDockMode("approvals");
        },
      },
      {
        id: "action:inspector",
        group: t("面板与导航", "Navigation"),
        title: t("切换右侧会话与主机检查器", "Toggle session & host inspector"),
        subtitle: t(
          "查看连接拓扑、AI 终端协作与策略开关",
          "View connection topology, AI terminal collaboration, and policy controls",
        ),
        icon: "inspector",
        keywords: "检查器 inspector 信息 策略 拓扑",
        run: () => {
          close();
          toggleDock("inspector");
        },
      },
      {
        id: "action:library",
        group: t("面板与导航", "Navigation"),
        title: t("前往连接库", "Go to Connections"),
        subtitle: t("浏览并管理全部主机", "Browse and manage all hosts"),
        icon: "grid",
        keywords: "连接库 主机库 library hosts connections",
        run: () => {
          close();
          openLibrary();
        },
      },
      {
        id: "action:history",
        group: t("面板与导航", "Navigation"),
        title: t("前往任务与回放", "Go to Jobs & Replay"),
        subtitle: t(
          "查看实时任务流、历史分页、脚本归档与交互终端回放",
          "View live jobs, history, archived scripts, and terminal replays",
        ),
        icon: "clock",
        keywords: "任务与回放 任务历史 AI任务流 归档 history jobs archive replay",
        run: () => {
          close();
          openHistory();
        },
      },
      {
        id: "action:lang-system",
        group: t("语言", "Language"),
        title: t("界面语言：跟随系统", "Language: System"),
        badge: languageMode === "system" ? t("当前", "Active") : undefined,
        badgeTone: "live",
        icon: "settings",
        keywords: "语言 跟随系统 language locale system auto i18n 中文 english",
        run: () => {
          close();
          setLanguageMode("system");
        },
      },
      {
        id: "action:lang-zh",
        group: t("语言", "Language"),
        title: t("界面语言：简体中文", "Language: 简体中文 (Chinese)"),
        badge: languageMode === "zh-CN" ? t("当前", "Active") : undefined,
        badgeTone: "live",
        icon: "settings",
        keywords: "语言 中文 简体中文 language chinese zh-cn",
        run: () => {
          close();
          setLanguageMode("zh-CN");
        },
      },
      {
        id: "action:lang-en",
        group: t("语言", "Language"),
        title: t("界面语言：English", "Language: English"),
        badge: languageMode === "en" ? t("当前", "Active") : undefined,
        badgeTone: "live",
        icon: "settings",
        keywords: "语言 英文 英语 language english en",
        run: () => {
          close();
          setLanguageMode("en");
        },
      },
      {
        id: "action:theme-system",
        group: t("外观", "Appearance"),
        title: t("显示模式：跟随系统", "Display mode: System"),
        badge: themeMode === "system" ? t("当前", "Active") : undefined,
        badgeTone: "live",
        icon: "settings",
        keywords: "主题 外观 跟随系统 theme system auto",
        run: () => {
          close();
          setThemeMode("system");
        },
      },
      {
        id: "action:theme-light",
        group: t("外观", "Appearance"),
        title: t("显示模式：浅色", "Display mode: Light"),
        badge: themeMode === "light" ? t("当前", "Active") : undefined,
        badgeTone: "live",
        icon: "settings",
        keywords: "主题 外观 浅色 亮色 theme light",
        run: () => {
          close();
          setThemeMode("light");
        },
      },
      {
        id: "action:theme-dark",
        group: t("外观", "Appearance"),
        title: t("显示模式：深色", "Display mode: Dark"),
        badge: themeMode === "dark" ? t("当前", "Active") : undefined,
        badgeTone: "live",
        icon: "settings",
        keywords: "主题 外观 暗色 深色 theme dark",
        run: () => {
          close();
          setThemeMode("dark");
        },
      },
      {
        id: "action:privacy",
        group: t("设置", "Settings"),
        title: t("隐私防护与脱敏规则", "Privacy shield & redaction rules"),
        subtitle: t(
          "配置 AI 敏感信息脱敏规则与本地模型",
          "Configure sensitive data redaction rules and local guard model",
        ),
        icon: "shield",
        keywords: "隐私 脱敏 privacy redaction model",
        run: () => {
          close();
          openPrivacy("rules");
        },
      },
      {
        id: "action:ai-setup",
        group: t("导航", "Navigation"),
        title: t("AI 接入", "AI Setup"),
        subtitle: t(
          "连接 AI 工具、安装 Skill 或检查 CLI 状态",
          "Connect AI tools, install skills, or check CLI status",
        ),
        icon: "link",
        keywords: "AI 接入 配置 连接 Codex Claude Skill 诊断 diagnostics cli version setup",
        run: () => {
          close();
          openAISetup();
        },
      },
    );

    const q = query.trim().toLocaleLowerCase();
    if (!q) return commands;
    const tokens = q.split(/\s+/).filter(Boolean);
    return commands.filter((item) => {
      const haystack =
        `${item.title} ${item.subtitle ?? ""} ${item.keywords}`.toLocaleLowerCase();
      return tokens.every((tok) => haystack.includes(tok));
    });
  }, [
    t,
    languageMode,
    setLanguageMode,
    snapshot,
    pending,
    openApproval,
    terminals,
    hostMap,
    activeWorkspaceId,
    setActiveWorkspaceId,
    themeMode,
    setThemeMode,
    activeHost,
    query,
    close,
    focusOrOpenHost,
    focusTerminal,
    getTerminalLabel,
    openNewTerminal,
    openHostTasks,
    connectHost,
    onAddViaJump,
    setDockMode,
    onOpenWorkspaces,
    onAddHost,
    toggleDock,
    openLibrary,
    openHistory,
    openPrivacy,
    openAISetup,
    onToggleSidebar,
    refresh,
  ]);

  useEffect(() => {
    setActiveIndex(0);
  }, [query]);

  useEffect(() => {
    const active = listRef.current?.querySelector<HTMLElement>(
      `[data-palette-index="${activeIndex}"]`,
    );
    active?.scrollIntoView({ block: "nearest" });
  }, [activeIndex]);

  const clampedIndex = items.length
    ? Math.min(activeIndex, items.length - 1)
    : 0;

  return (
    <Dialog.Root
      open
      onOpenChange={(next) => {
        if (!next) close();
      }}
    >
      <Dialog.Portal container={typeof document !== "undefined" ? document.body : undefined}>
        <Dialog.Overlay className="dialog-backdrop" />
        <Dialog.Content
          aria-modal="true"
          aria-label={t("全局快速切换", "Command palette")}
          aria-describedby={undefined}
          className="dialog-surface command-palette"
          onOpenAutoFocus={(e) => {
            e.preventDefault();
            inputRef.current?.focus();
          }}
          onEscapeKeyDown={(e) => {
            e.preventDefault();
            if (e.isComposing || e.keyCode === 229) return;
            close();
          }}
        >
          <Dialog.Title className="sr-only">{t("全局快速切换", "Command palette")}</Dialog.Title>
          {modalBanner}
      <div className="pal-input-row">
        <Icon name="search" />
        <Input appearance="embedded"
          ref={inputRef}
          role="combobox"
          aria-expanded="true"
          aria-controls={listId}
          aria-autocomplete="list"
          aria-activedescendant={items.length ? listId + "-" + clampedIndex : undefined}
          aria-label={t("搜索主机、待审批事项或命令", "Search hosts, pending approvals, or commands")}
          placeholder={t("跳转到主机、待审批事项或执行操作…", "Jump to a host, approval, or run a command…")}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) {
              if (e.key === "Escape") e.preventDefault();
              e.stopPropagation();
              return;
            }
            if (e.key === "ArrowDown") {
              e.preventDefault();
              if (items.length) setActiveIndex((i) => (i + 1) % items.length);
            } else if (e.key === "ArrowUp") {
              e.preventDefault();
              if (items.length)
                setActiveIndex((i) => (i - 1 + items.length) % items.length);
            } else if (e.key === "Enter") {
              e.preventDefault();
              items[clampedIndex]?.run();
            }
          }}
        />
        <kbd>Esc</kbd>
      </div>

      <div className="pal-list" id={listId} ref={listRef} role="listbox" aria-label={t("搜索结果", "Search results")}>
        {items.length ? (
          items.map((item, idx) => {
            const showGroup = idx === 0 || items[idx - 1].group !== item.group;
            const active = idx === clampedIndex;
            return (
              <div key={item.id}>
                {showGroup && <div className="pal-group">{item.group}</div>}
                <ButtonBase
                  role="option"
                  tabIndex={-1}
                  id={listId + "-" + idx}
                  aria-selected={active}
                  data-palette-index={idx}
                  className={`pal-item ${active ? "active" : ""}`}
                  onMouseMove={() => setActiveIndex(idx)}
                  onMouseDown={(event) => event.preventDefault()}
                  onClick={item.run}
                >
                  <Icon name={item.icon} />
                  <span className="pal-item-text">
                    <strong>{item.title}</strong>
                    {item.subtitle && <small>{item.subtitle}</small>}
                  </span>
                  {item.badge && (
                    <span
                      style={{
                        fontSize: "var(--text-small)",
                        flex: "none",
                        color: active
                          ? "var(--ink-selected)"
                          : item.badgeTone === "live"
                            ? "var(--live)"
                            : item.badgeTone === "warn" ? "var(--warn)" : "var(--ink-3)",
                      }}
                    >
                      {item.badge}
                    </span>
                  )}
                </ButtonBase>
              </div>
            );
          })
        ) : (
          <div style={{ padding: "var(--space-24)", textAlign: "center", color: "var(--ink-3)" }}>
            {t("没有匹配的主机、任务或操作", "No matching hosts, jobs, or commands")}
          </div>
        )}
      </div>

      <div className="pal-foot" aria-hidden="true">
        <span>
          <kbd>↑</kbd> <kbd>↓</kbd> {t("选择", "Select")}
        </span>
        <span>
          <kbd>↵</kbd> {t("执行", "Run")}
        </span>
        <span>
          <kbd>Esc</kbd> {t("关闭", "Close")}
        </span>
      </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
