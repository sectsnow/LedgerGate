import { useEffect, useState, type MouseEvent } from "react";
import { ArrowRight, ChevronRight, LogOut, Menu, PanelLeftClose, PanelLeftOpen, Search, Settings2, UserRound, type LucideIcon } from "lucide-react";
import BrandMark from "./BrandMark";
import { Dialog, SearchInput } from "./WorkspaceControls";
import { analyticsTabs, monitorTabs, settingsTabs, workspacePage } from "./workspaceNavigation";

type WorkspacePage = { id: string; name: string; icon: LucideIcon; parent?: string };
const pageTabs: Partial<Record<string, readonly { id: string; name: string }[]>> = {
  analytics: analyticsTabs,
  monitor: monitorTabs,
  settings: settingsTabs,
};
const compactSidebarQuery = "(max-width: 1150px)";

export default function WorkspaceHeader({ groups, route, badAccounts, navigate, logout }: {
  groups: { name: string; pages: WorkspacePage[] }[];
  route: string;
  badAccounts: number;
  navigate: (id: string) => void;
  logout: () => void;
}) {
  const [dialog, setDialog] = useState<"search" | "navigation" | null>(null);
  const [query, setQuery] = useState("");
  const [sidebarPreference, setSidebarPreference] = useState<boolean | null>(() => {
    try {
      const saved = localStorage.getItem("ledgergate-sidebar-collapsed");
      return saved === null ? null : saved === "1";
    } catch { return null; }
  });
  const [compact, setCompact] = useState(() => window.matchMedia(compactSidebarQuery).matches);
  const collapsed = sidebarPreference ?? compact;
  const shortcut = navigator.platform.startsWith("Mac") ? "⌘ K" : "Ctrl K";
  const keyword = query.trim().toLowerCase();
  const pages = groups.flatMap(group => group.pages);
  const matches = keyword ? pages.flatMap(page => [
    page,
    ...(pageTabs[page.id] ?? []).map(tab => ({
      id: `${page.id}/${tab.id}`, name: tab.name, icon: page.icon, parent: page.name,
    })),
  ]).filter(page => page.name.toLowerCase().includes(keyword) || page.id.includes(keyword)) : pages;
  const [current, section, detail] = route.split("/");
  const currentPage = pages.find(page => page.id === current);
  const accountChannels = current === "accounts" && !!section;
  const analysisDetail = current === "analytics" && detail === "detail" && analyticsTabs.find(tab => tab.id === section);
  const accountCount = badAccounts > 0 && (
    <span className="badge low nav-count" aria-label={`${badAccounts} 个账户需处理`}>{badAccounts}</span>
  );

  useEffect(() => {
    const media = window.matchMedia(compactSidebarQuery);
    const update = () => setCompact(media.matches);
    update();
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, []);

  useEffect(() => {
    const searchShortcut = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.isComposing || event.altKey || event.shiftKey) return;
      const target = event.target;
      const editing = target instanceof HTMLElement && (target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName));
      const command = (event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "k";
      const slash = !event.ctrlKey && !event.metaKey && event.key === "/" && !editing;
      if (!command && !slash) return;
      if (dialog || document.querySelector('[data-slot="dialog-content"][data-state="open"]')) {
        if (command && dialog === "search") event.preventDefault();
        return;
      }
      event.preventDefault();
      setQuery("");
      setDialog("search");
    };
    window.addEventListener("keydown", searchShortcut);
    return () => window.removeEventListener("keydown", searchShortcut);
  }, [dialog]);

  function choose(id: string) {
    setDialog(null);
    navigate(id);
  }

  function link(item: WorkspacePage, closeAfterSelect = false, className?: string, active = current === item.id) {
    return (
      <a
        key={item.id}
        className={className}
        href={`#${workspacePage(item.id)}`}
        title={item.name}
        aria-label={item.parent ? `${item.name}，${item.parent}` : item.name}
        aria-current={active ? "page" : undefined}
        onClick={closeAfterSelect ? (event: MouseEvent<HTMLAnchorElement>) => {
          if (event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return;
          event.preventDefault();
          choose(item.id);
        } : undefined}
      >
        <item.icon className="workspace-link-icon" size={17} aria-hidden="true" />
        <span className={className ? "workspace-sidebar-label" : undefined}>{item.name}</span>
        {item.parent && <small className="workspace-search-parent">{item.parent}</small>}
        {item.id === "accounts" && accountCount}
      </a>
    );
  }

  return (
    <header className="workspace-bar">
      <aside className={`workspace-sidebar${collapsed ? " is-collapsed" : ""}`} aria-label="工作区导航">
        <div className="workspace-sidebar-header">
          <a className="workspace-sidebar-brand" href="#overview" aria-label="LedgerGate 首页">
            <BrandMark />
            <span className="workspace-sidebar-label">LedgerGate</span>
          </a>
        </div>
        <nav className="workspace-sidebar-nav" aria-label="工作区">
          {groups.map(group => (
            <div className="workspace-sidebar-group" key={group.name}>
              <span className="workspace-sidebar-group-label">{group.name}</span>
              <div className="workspace-sidebar-group-links">
                {group.pages.map(item => link(item, false, "workspace-sidebar-link"))}
              </div>
            </div>
          ))}
        </nav>
        <div className="workspace-sidebar-footer">
          <button
            type="button"
            className="workspace-sidebar-collapse"
            aria-label={collapsed ? "展开侧栏" : "收起侧栏"}
            aria-pressed={collapsed}
            onClick={() => {
              const next = !collapsed;
              setSidebarPreference(next);
              try { localStorage.setItem("ledgergate-sidebar-collapsed", next ? "1" : "0"); } catch { /* 浏览器禁用存储时保留本页选择。 */ }
            }}
          >
            {collapsed ? <PanelLeftOpen size={18} aria-hidden="true" /> : <PanelLeftClose size={18} aria-hidden="true" />}
            <span className="workspace-sidebar-label">{collapsed ? "展开侧栏" : "收起侧栏"}</span>
          </button>
        </div>
      </aside>
      <div className="workspace-topbar">
        <button
          type="button"
          className="icon-button workspace-menu"
          aria-label="打开工作区导航"
          aria-haspopup="dialog"
          onClick={() => setDialog("navigation")}
        >
          <Menu size={20} aria-hidden="true" />
        </button>
        {(accountChannels || analysisDetail) && currentPage && (
          <nav className="workspace-breadcrumb" aria-label="面包屑导航">
            <a href={`#${workspacePage(currentPage.id)}`}>{currentPage.name}</a>
            <ChevronRight size={14} aria-hidden="true" />
            {analysisDetail && <>
              <a href={`#analytics/${analysisDetail.id}`}>{analysisDetail.name}</a>
              <ChevronRight size={14} aria-hidden="true" />
            </>}
            <span aria-current="page">{accountChannels ? "渠道" : "详情"}</span>
          </nav>
        )}
        <div className="workspace-actions">
          <button
            type="button"
            className="workspace-search-trigger"
            aria-label="搜索管理页面"
            aria-keyshortcuts="Control+K Meta+K /"
            aria-haspopup="dialog"
            onClick={() => { setQuery(""); setDialog("search"); }}
          >
            <Search size={16} aria-hidden="true" />
            <span>搜索</span>
            <kbd aria-hidden="true">{shortcut}</kbd>
          </button>
          <details
            className="workspace-user"
            onBlur={event => { if (!event.currentTarget.contains(event.relatedTarget)) event.currentTarget.open = false; }}
            onKeyDown={event => {
              if (event.key !== "Escape" || !event.currentTarget.open) return;
              event.preventDefault();
              event.currentTarget.open = false;
              event.currentTarget.querySelector("summary")?.focus();
            }}
          >
            <summary aria-label="管理员菜单"><UserRound size={17} aria-hidden="true" /></summary>
            <div className="workspace-user-menu">
              <span>管理员</span>
              <a href="#settings/general" onClick={event => { event.currentTarget.closest("details")!.open = false; }}><Settings2 size={16} aria-hidden="true" />外观与账户</a>
              <button type="button" onClick={logout}><LogOut size={16} aria-hidden="true" />退出登录</button>
            </div>
          </details>
        </div>
      </div>
      {dialog === "navigation" && (
        <Dialog className="workspace-drawer" title="工作区" dismissOnOutsideClick close={() => setDialog(null)}>
          <nav className="workspace-dialog-links" aria-label="工作区">
            {groups.map(group => (
              <div className="workspace-nav-group" key={group.name} role="group" aria-label={group.name}>
                <span className="workspace-nav-group-label" aria-hidden="true">{group.name}</span>
                <div className="workspace-nav-group-links">{group.pages.map(item => link(item, true))}</div>
              </div>
            ))}
          </nav>
        </Dialog>
      )}
      {dialog === "search" && (
        <Dialog className="workspace-command" title="搜索管理页面" dismissOnOutsideClick close={() => setDialog(null)}>
          <form role="search" onSubmit={event => {
            event.preventDefault();
            if (matches[0]) choose(matches[0].id);
          }}>
            <SearchInput autoFocus aria-label="页面名称" placeholder="输入页面名称" value={query} onValueChange={setQuery}>
              <button type="submit" className="icon-button" aria-label="打开首个匹配页面" disabled={!matches.length}><ArrowRight size={17} aria-hidden="true" /></button>
            </SearchInput>
          </form>
          <nav className="workspace-dialog-links" aria-label="页面搜索结果">
            {matches.length ? matches.map(item => link(item, true, undefined, route === item.id)) : <p role="status">没有匹配的页面</p>}
          </nav>
        </Dialog>
      )}
    </header>
  );
}
