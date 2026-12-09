import { useEffect, useState, type MouseEvent } from "react";
import * as NavigationMenu from "@radix-ui/react-navigation-menu";
import { ArrowRight, ChevronDown, LogOut, Menu, Search, Settings2, UserRound, type LucideIcon } from "lucide-react";
import BrandMark from "./BrandMark";
import { Dialog, SearchInput } from "./WorkspaceControls";
import { workspacePage } from "./workspaceNavigation";

type WorkspacePage = { id: string; name: string; icon: LucideIcon };

export default function WorkspaceHeader({ groups, current, badAccounts, navigate, logout }: {
  groups: { name: string; pages: WorkspacePage[] }[];
  current: string;
  badAccounts: number;
  navigate: (id: string) => void;
  logout: () => void;
}) {
  const [dialog, setDialog] = useState<"search" | "navigation" | null>(null);
  const [query, setQuery] = useState("");
  const shortcut = navigator.platform.startsWith("Mac") ? "⌘ K" : "Ctrl K";
  const keyword = query.trim().toLowerCase();
  const matches = groups.flatMap(group => group.pages.filter(page => page.name.includes(keyword) || page.id.includes(keyword)));
  const accountCount = badAccounts > 0 && (
    <span className="badge low nav-count" aria-label={`${badAccounts} 个账户需处理`}>{badAccounts}</span>
  );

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

  function link(item: WorkspacePage, closeAfterSelect = false) {
    return (
      <a
        key={item.id}
        href={`#${workspacePage(item.id)}`}
        aria-label={item.name}
        aria-current={current === item.id ? "page" : undefined}
        onClick={closeAfterSelect ? (event: MouseEvent<HTMLAnchorElement>) => {
          if (event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return;
          event.preventDefault();
          choose(item.id);
        } : undefined}
      >
        <item.icon className="workspace-link-icon" size={17} aria-hidden="true" />
        <span>{item.name}</span>
        {item.id === "accounts" && accountCount}
      </a>
    );
  }

  return (
    <header className="workspace-bar">
      <div className="workspace-bar-inner">
        <a className="brand" href="#overview" aria-label="LedgerGate 首页">
          <BrandMark />
          <span>LedgerGate</span>
        </a>
        <NavigationMenu.Root className="workspace-nav" aria-label="工作区" delayDuration={120} skipDelayDuration={0}>
          <NavigationMenu.List className="workspace-nav-list">
            {groups.map(group => (
              <NavigationMenu.Item className="workspace-nav-item" key={group.name} value={group.name}>
                {group.pages.length === 1 ? (
                  <NavigationMenu.Link active={current === group.pages[0].id} asChild>{link(group.pages[0])}</NavigationMenu.Link>
                ) : (
                  <>
                    <NavigationMenu.Trigger className="workspace-nav-trigger" data-current={group.pages.some(page => page.id === current) || undefined}>
                      {group.name}
                      {group.pages.some(page => page.id === "accounts") && accountCount}
                      <ChevronDown size={14} aria-hidden="true" />
                    </NavigationMenu.Trigger>
                    <NavigationMenu.Content className="workspace-nav-content">
                      {group.pages.map(item => (
                        <NavigationMenu.Link key={item.id} active={current === item.id} asChild>{link(item)}</NavigationMenu.Link>
                      ))}
                    </NavigationMenu.Content>
                  </>
                )}
              </NavigationMenu.Item>
            ))}
          </NavigationMenu.List>
        </NavigationMenu.Root>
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
          <button
            type="button"
            className="icon-button workspace-menu"
            aria-label="打开工作区导航"
            aria-haspopup="dialog"
            onClick={() => setDialog("navigation")}
          >
            <Menu size={20} aria-hidden="true" />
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
            {matches.length ? matches.map(item => link(item, true)) : <p role="status">没有匹配的页面</p>}
          </nav>
        </Dialog>
      )}
    </header>
  );
}
