import React, { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { version } from "../package.json";
import { ArrowLeft, ArrowUpRight, BellRing, ChartColumnIncreasing, CircleAlert, Database, FlaskConical, Gauge, History, KeyRound, LoaderCircle, Network, Plus, Radio, RefreshCw, SearchX, Settings2, ShieldCheck, Timer, Users, X } from "lucide-react";
import { api, type Account, type AccountRow, type Channel, type ChannelBatchInput, type ChannelBatchResult, type ChannelRow, type Group, type PriceSyncResult, type RuntimeOptions, type Settings } from "./api";
import { AccountDetail, AccountForm, Accounts } from "./Accounts";
import AdminPasswordPanel, { adminPasswordError } from "./AdminPasswordPanel";
import BrandMark from "./BrandMark";
import BuildInfoPanel, { buildDescription } from "./BuildInfoPanel";
import { ChannelForm, Channels } from "./Channels";
import Dashboard from "./Dashboard";
import GenerateModels from "./GenerateModels";
import GeoIPSettings from "./GeoIPSettings";
import ImportChannels from "./ImportChannels";
import LazyWorkspace from "./LazyWorkspace";
import { MonitorHistory } from "./MonitorActivity";
import ProxySettings from "./ProxySettings";
import RequestHistory from "./RequestHistory";
import { settingsSection, type SettingsSection } from "./settingsSection";
import ThemePicker from "./ThemePicker";
import { applyTheme, readTheme } from "./themes";
import useWorkspaceData from "./useWorkspaceData";
import { Button, Dialog, Empty, Field } from "./WorkspaceControls";
import { Input } from "./ui/input";
import { date } from "./workspaceFormat";
import { analyticsTabs, settingsTabs, monitorTabs, workspacePage, workspacePollInterval } from "./workspaceNavigation";
import { workspaceScrollElement } from "./workspaceScroll";
import { StatsLoading } from "./WorkspaceStats";
import WorkspaceHeader from "./WorkspaceHeader";
import WorkspaceTabs from "./WorkspaceTabs";
import "./shadcn.css";
import "./gateway-operations.css";
import "./style.css";
import "./themes.css";
import "./workspace-layout.css";
import "./genesis.css";

const BackupPanel = lazy(() => import("./BackupPanel"));
const DataTransferPanel = lazy(() => import("./DataTransferPanel"));
const NotificationPanel = lazy(() => import("./NotificationPanel"));
const Analytics = lazy(() => import("./Analytics"));
const AnalysisDetail = lazy(() => import("./AnalysisDetail"));
const Keys = lazy(() => import("./Keys"));
const Models = lazy(() => import("./Models").then(module => ({ default: module.Models })));
const GroupForm = lazy(() => import("./Models").then(module => ({ default: module.GroupForm })));
const ModelTests = lazy(() => import("./ModelTests"));
const WidgetCredentialPanel = lazy(() => import("./WidgetCredentialPanel"));

const navigationGroups = [
  { name: "总览", pages: [
    { id: "overview", name: "运行概览", icon: Gauge },
  ] },
  { name: "分析与排障", pages: [
    { id: "analytics", name: "统计分析", icon: ChartColumnIncreasing },
    { id: "requests", name: "请求记录", icon: History },
  ] },
  { name: "接入与调度", pages: [
    { id: "accounts", name: "上游账户", icon: Users },
    { id: "channels", name: "转发渠道", icon: Radio },
    { id: "models", name: "模型路由", icon: Network },
    { id: "model-tests", name: "模型测试", icon: FlaskConical },
    { id: "keys", name: "网关密钥", icon: KeyRound },
  ] },
  { name: "监控与系统", pages: [
    { id: "monitor", name: "监控中心", icon: BellRing },
    { id: "settings", name: "系统设置", icon: Settings2 },
  ] },
];
const pages = navigationGroups.flatMap(group => group.pages);

function Login({ done, notice }: { done: () => void; notice: string }) {
  const [setupRequired, setSetupRequired] = useState<boolean | null>(null);
  const [password, setPassword] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const passwordInput = useRef<HTMLInputElement>(null);
  useEffect(() => {
    let active = true;
    api<{ setup_required: boolean }>("/setup")
      .then((status) => { if (active) setSetupRequired(status.setup_required); })
      .catch((error) => { if (active) setError(error.message); });
    return () => { active = false; };
  }, []);
  useEffect(() => {
    if (setupRequired !== null && document.activeElement === document.body) passwordInput.current?.focus();
  }, [setupRequired]);
  return (
    <main className="login">
      <div className="login-brand">
        <BrandMark />
        <h1>LedgerGate</h1>
        <p>管理上游，连接模型。</p>
      </div>
      <form
        className="login-form"
        onSubmit={async (e) => {
          e.preventDefault();
          if (setupRequired === null) return;
          if (setupRequired) {
            const invalid = adminPasswordError(password, confirmation);
            if (invalid) { setError(invalid); return; }
          }
          setBusy(true);
          setError("");
          try {
            await api(setupRequired ? "/setup" : "/login", "POST", {
              password,
              ...(setupRequired ? { confirm_password: confirmation } : {}),
            });
            done();
          } catch (e) {
            setError((e as Error).message);
            if (setupRequired) {
              await api<{ setup_required: boolean }>("/setup")
                .then((status) => setSetupRequired(status.setup_required))
                .catch(() => undefined);
            }
          } finally {
            setBusy(false);
          }
        }}
      >
        <ShieldCheck size={25} />
        <h2>{setupRequired ? "设置管理员密码" : "登录控制台"}</h2>
        {setupRequired !== false && <p>
          {setupRequired === null ? "正在检查初始化状态…" : "首次使用，请设置 8–72 字节的管理员密码，设置后自动登录。"}
        </p>}
        <Field label="管理员密码">
          <Input
            ref={passwordInput}
            type="password"
            autoComplete={setupRequired ? "new-password" : "current-password"}
            disabled={busy || setupRequired === null}
            required
            aria-invalid={!!error && setupRequired !== null || undefined}
            aria-describedby={error ? "login-error" : undefined}
            value={password}
            onChange={(e) => { setPassword(e.target.value); setError(""); }}
          />
        </Field>
        {setupRequired && (
          <Field label="确认密码">
            <Input
              type="password"
              autoComplete="new-password"
              required
              disabled={busy}
              aria-invalid={!!error || undefined}
              aria-describedby={error ? "login-error" : undefined}
              value={confirmation}
              onChange={(e) => { setConfirmation(e.target.value); setError(""); }}
            />
          </Field>
        )}
        {error && (
          <p className="form-error" role="alert" id="login-error">
            {error}
          </p>
        )}
        {notice && <p className="login-notice" role="status">{notice}</p>}
        {setupRequired === null && error && <button type="button" className="secondary" onClick={() => location.reload()}>重新连接</button>}
        <Button variant="default" size="lg" busy={busy || setupRequired === null} type="submit">
          {setupRequired ? "设置并进入控制台" : "进入控制台"}
          <ArrowUpRight size={17} />
        </Button>
      </form>
    </main>
  );
}

function App() {
  const [theme, setTheme] = useState(readTheme);
  useLayoutEffect(() => applyTheme(theme), [theme]);
  const [authenticated, setAuthenticated] = useState<boolean | null>(null);
  const [loginNotice, setLoginNotice] = useState("");
  const [page, setPage] = useState(() => workspacePage(location.hash.slice(1)));
  useLayoutEffect(() => { if (authenticated) workspaceScrollElement()?.scrollTo(0, 0); }, [page, authenticated]);
  const [notice, setNotice] = useState({ text: "" });
  const message = notice.text;
  const setMessage = useCallback((text: string) => setNotice({ text }), []);
  useEffect(() => {
    if (!notice.text) return;
    const timer = window.setTimeout(() => setNotice({ text: "" }), 5000);
    return () => window.clearTimeout(timer);
  }, [notice]);
  const [loading, setLoading] = useState(false);
  const [accountEdit, setAccountEdit] = useState<AccountRow | "new" | null>(
    null,
  );
  const [channelEdit, setChannelEdit] = useState<ChannelRow | "new" | null>(
    null,
  );
  const [newChannelAccount, setNewChannelAccount] = useState<Account | null>(
    null,
  );
  const [showChannelModels, setShowChannelModels] = useState(false);
  const [groupEdit, setGroupEdit] = useState<Group | "new" | null>(null);
  const [priceSyncBusy, setPriceSyncBusy] = useState(false);
  const [priceSyncResult, setPriceSyncResult] = useState<PriceSyncResult | null>(null);
  const [settingsRevision, setSettingsRevision] = useState(0);
  const [requestRevision, setRequestRevision] = useState(0);
  const [modelTestRevision, setModelTestRevision] = useState(0);
  const [generateModels, setGenerateModels] = useState(false);
  const [detail, setDetail] = useState<Account | null>(null);
  const [importAccount, setImportAccount] = useState<Account | null>(null);
  const {data,error:workspaceError,refresh,clear}=useWorkspaceData(page,authenticated,setMessage);
  const navigate = (id: string) => {
    const next=workspacePage(id);
    location.hash=next;
    setPage(next);
  };
  useEffect(() => {
    api("/session")
      .then(() => setAuthenticated(true))
      .catch(() => setAuthenticated(false));
    const expired = (event: Event) => {
      if (event instanceof CustomEvent && typeof event.detail === "string") setLoginNotice(event.detail);
      setAuthenticated(false);
      clear();
      setAccountEdit(null);
      setChannelEdit(null);
      setGroupEdit(null);
      setPriceSyncResult(null);
      setGenerateModels(false);
      setDetail(null);
      setImportAccount(null);
    };
    const hash = () => {
      const next=workspacePage(location.hash.slice(1));
      if(location.hash.slice(1)!==next)history.replaceState(null,"",`#${next}`);
      setPage(next);
    };
    hash();
    window.addEventListener("session-expired", expired);
    window.addEventListener("hashchange", hash);
    return () => {
      window.removeEventListener("session-expired", expired);
      window.removeEventListener("hashchange", hash);
    };
  }, []);
  async function logout() {
    try { await api("/logout","POST");setAuthenticated(false);clear(); }
    catch(error) { setMessage((error as Error).message); }
  }
  async function run(task: () => Promise<unknown>, success = "已完成") {
    try {
      await task();
      await refresh();
      setMessage(success);
    } catch (e) {
      setMessage((e as Error).message);
    }
  }
  async function setMonitoring(account: Account, enabled: boolean) {
    await run(
      () => api(`/accounts/${account.id}/monitoring`, "PATCH", { enabled }),
      enabled ? "已恢复监控及关联渠道、模型路由" : "已停止监控，关联渠道和模型路由已暂停",
    );
  }
  async function removeChannel(channel: Channel) {
    try {
      await api(`/channels/${channel.id}?detach_routes=true`, "DELETE");
      await refresh();
      setMessage(`渠道“${channel.name}”已删除`);
    } catch (error) {
      setMessage((error as Error).message);
      throw error;
    }
  }
  async function batchChannels(input: ChannelBatchInput) {
    const result = await api<ChannelBatchResult>(
      "/channels/batch",
      "POST",
      input,
    );
    if (input.action === "delete")
      setMessage(
        `批量删除完成，成功 ${result.succeeded} 条，失败 ${result.failed} 条。`,
      );
    try {
      await refresh();
    } catch (error) {
      setMessage(
        `批量操作已完成，刷新列表失败，请刷新重试（${(error as Error).message}）`,
      );
    }
    return result;
  }
  if (authenticated === null)
    return (
      <div className="loading-screen">
        <LoaderCircle className="spin" />
        正在连接 LedgerGate…
      </div>
    );
  if (!authenticated) return <Login notice={loginNotice} done={() => { setLoginNotice(""); setAuthenticated(true); }} />;
  const route=page.split("?")[0];
  const section=route.split("/")[1];
  const current = pages.find((p) => p.id === route.split("/")[0]) || pages[0];
  const accountID = route.match(/^accounts\/(\d+)\/channels$/)?.[1];
  const selectedAccount = data?.accounts?.find(
    (row) => row.account.id === Number(accountID),
  )?.account;
  const pageTitle = accountID ? `${selectedAccount?.name || "账户"}的渠道` : current.name;
  const badAccounts =
    data?.accounts?.filter(
      (r) => r.account.enabled && ["low", "error"].includes(r.account.status),
    ).length || 0;
  const addAccount = () => {
    navigate("accounts");
    setAccountEdit("new");
  };
  const addChannel = (account: Account | null = null) => {
    setNewChannelAccount(account);
    setShowChannelModels(false);
    setChannelEdit("new");
  };
  const editChannel = (row: ChannelRow, showModels = false) => {
    setShowChannelModels(showModels);
    setChannelEdit(row);
  };
  return (
    <div className="shell">
      <WorkspaceHeader groups={navigationGroups} current={current.id} badAccounts={badAccounts} navigate={navigate} logout={() => void logout()} />
      <main>
        <div className="page-content" role="region" aria-label={`${pageTitle}内容`} tabIndex={0}>
          <header className="topbar" data-page={current.id}>
            <div className="page-header">
              <div>
                {accountID && (
                  <button
                    className="text-button account-back"
                    onClick={() => navigate("accounts")}
                  >
                    <ArrowLeft size={15} />
                    返回上游账户
                  </button>
                )}
                <h1 title={pageTitle}>{pageTitle}</h1>
                {selectedAccount && (
                  <p className="account-channel-site" title={selectedAccount.base_url}>
                    {selectedAccount.base_url}
                  </p>
                )}
              </div>
              <div className="header-actions">
                <Button
                  variant="outline"
                  busy={loading}
                  onClick={async () => {
                    setLoading(true);
                    try {
                      if (current.id === "requests") setRequestRevision(value => value + 1);
                      await refresh();
                      if (current.id === "model-tests") setModelTestRevision(value => value + 1);
                    } catch (e) {
                      setMessage((e as Error).message);
                    } finally {
                      setLoading(false);
                    }
                  }}
                >
                  <RefreshCw size={16} />
                  刷新
                </Button>
                {["overview", "accounts"].includes(current.id) && !accountID && (
                  <Button variant="default" onClick={addAccount}>
                    <Plus size={17} />
                    接入账户
                  </Button>
                )}
                {selectedAccount && (
                  <button
                    className="secondary"
                    onClick={() => setImportAccount(selectedAccount)}
                  >
                    导入已有密钥
                  </button>
                )}
                {(current.id === "channels" || selectedAccount) && (
                  <Button
                    variant="default"
                    onClick={() => addChannel(selectedAccount || null)}
                  >
                    <Plus size={17} />
                    添加渠道
                  </Button>
                )}
                {current.id === "models" && (
                  <Button
                    variant="outline"
                    busy={priceSyncBusy}
                    disabled={!data?.groups.length}
                    onClick={async () => {
                      setPriceSyncBusy(true);
                      try {
                        const result = await api<PriceSyncResult>("/groups/sync-prices", "POST");
                        await refresh();
                        setPriceSyncResult(result);
                      } catch (error) {
                        setMessage((error as Error).message);
                      } finally {
                        setPriceSyncBusy(false);
                      }
                    }}
                  >
                    同步价格
                  </Button>
                )}
                {current.id === "models" && (
                  <Button
                    variant="outline"
                    onClick={() => setGenerateModels(true)}
                  >
                    <Network size={17} />
                    从渠道生成
                  </Button>
                )}
                {current.id === "models" && (
                  <Button variant="default" onClick={() => setGroupEdit("new")}>
                    <Plus size={17} />
                    添加模型
                  </Button>
                )}
              </div>
            </div>
          </header>
          {message && (
            <div className="notice" role="status">
              <span>{message}</span>
              <button
                className="icon-button"
                aria-label="关闭提示"
                onClick={() => setMessage("")}
              >
                <X size={16} />
              </button>
            </div>
          )}
          {!data && current.id === "overview" && !workspaceError ? <StatsLoading label="正在读取工作空间" overview /> : !data ? (
            <div className="panel">
              <Empty title={workspaceError ? "读取工作空间失败" : "正在读取工作空间"} detail={workspaceError ? "请检查服务连接后重试。" : undefined} icon={workspaceError ? <CircleAlert size={25} aria-hidden="true" /> : <LoaderCircle size={25} className="spin" aria-hidden="true" />} action={workspaceError ? <button className="secondary" onClick={()=>{setMessage("");void refresh().catch(error=>setMessage(error.message));}}>重新加载</button> : undefined} />
            </div>
          ) : (
            <>
              {current.id === "overview" && <Dashboard data={data} navigate={navigate} dialog={Dialog} addAccount={addAccount} />}
              {current.id === "analytics" && <>
                <WorkspaceTabs prefix="analytics" tabs={analyticsTabs} selected={section} label="统计分析分类" />
                <LazyWorkspace key={route}><Suspense fallback={<p role="status">正在加载统计页面…</p>}>{route.endsWith("/detail") ? <AnalysisDetail page={page} revision={data} /> : <Analytics data={data} tab={section} navigate={navigate} />}</Suspense></LazyWorkspace>
              </>}
              {current.id === "accounts" && !accountID && (
                <Accounts
                  rows={data.accounts}
                  monitor={setMonitoring}
                  channels={data.channels}
                  openChannels={(account) =>
                    navigate(`accounts/${account.id}/channels`)
                  }
                  edit={setAccountEdit}
                  detail={setDetail}
                  importKeys={setImportAccount}
                  run={run}
                />
              )}
              {current.id === "accounts" &&
                accountID &&
                (selectedAccount ? (
                  <Channels
                    key={selectedAccount.id}
                    data={data}
                    account={selectedAccount}
                    edit={editChannel}
                    create={addChannel}
                    remove={removeChannel}
                    batch={batchChannels}
                    openAccount={(account) =>
                      navigate(`accounts/${account.id}/channels`)
                    }
                    run={run}
                  />
                ) : (
                  <div className="panel">
                    <Empty
                      title="账户不存在"
                      icon={<SearchX size={25} aria-hidden="true" />}
                      detail="请返回账户列表选择可用账户。"
                    />
                  </div>
                ))}
              {current.id === "channels" && (
                <Channels
                  data={data}
                  edit={editChannel}
                  create={addChannel}
                  remove={removeChannel}
                  batch={batchChannels}
                  openAccount={(account) =>
                    navigate(`accounts/${account.id}/channels`)
                  }
                  run={run}
                />
              )}
              {current.id === "models" && (
                <LazyWorkspace key={route}>
                  <Suspense fallback={<p role="status">正在加载模型路由…</p>}>
                    <Models data={data} edit={setGroupEdit} run={run} refresh={refresh} />
                    {groupEdit && <GroupForm
                      group={groupEdit === "new" ? undefined : groupEdit}
                      channels={data.channels}
                      accounts={data.accounts}
                      close={() => setGroupEdit(null)}
                      saved={refresh}
                    />}
                  </Suspense>
                </LazyWorkspace>
              )}
              {current.id === "model-tests" && (
                <LazyWorkspace key={route}>
                  <Suspense fallback={<p role="status">正在加载模型测试…</p>}>
                    <ModelTests channels={data.channels} accounts={data.accounts} groups={data.groups} revision={modelTestRevision} changed={refresh} />
                  </Suspense>
                </LazyWorkspace>
              )}
              {current.id === "keys" && <LazyWorkspace key={route}><Suspense fallback={<p role="status">正在加载网关密钥…</p>}><Keys data={data} run={run} /></Suspense></LazyWorkspace>}
              {current.id === "requests" && (
                <RequestHistory key={page} channels={data.channels} dialog={Dialog} revision={requestRevision} initialQuery={new URLSearchParams(page.split("?",2)[1]).get("q") ?? ""} />
              )}
              {current.id === "monitor" && <>
                <WorkspaceTabs prefix="monitor" tabs={monitorTabs} selected={section} label="监控中心分类" />
                <MonitorHistory key={section} mode={section==="rates" ? "rate-changes" : section==="announcements" ? "announcements" : "alerts"} accounts={data.accounts} revision={data} dialog={Dialog} />
              </>}
              {current.id === "settings" && <>
                <WorkspaceTabs prefix="settings" tabs={settingsTabs} selected={section} label="系统设置分类" />
                {section==="general" && <><ThemePicker value={theme} change={setTheme} /><AdminPasswordPanel /></>}
                {section==="runtime" && <><ProxySettings key={settingsRevision} /><GeoIPSettings key={`geoip-${settingsRevision}`} /><SettingsForm key={`runtime-${settingsRevision}`} section="runtime" settings={data.settings} run={run} /></>}
                {section === "notifications" && <>
                  <LazyWorkspace key={route}>
                    <Suspense fallback={<p role="status">正在加载通知渠道…</p>}>
                      <NotificationPanel key={`notifications-${settingsRevision}`} accounts={data.accounts} defaultRetries={data.settings.runtime.notification_retries} dialog={Dialog} field={Field} />
                    </Suspense>
                  </LazyWorkspace>
                  <SettingsForm key={`notify-${settingsRevision}`} section="notifications" settings={data.settings} run={run} />
                </>}
                {section==="widget" && (
                  <LazyWorkspace key={route}>
                    <Suspense fallback={<p role="status">正在加载小部件设置…</p>}>
                      <WidgetCredentialPanel key={`widget-${settingsRevision}`} />
                    </Suspense>
                  </LazyWorkspace>
                )}
                {section === "data" && <>
                  <SettingsForm key={`data-${settingsRevision}`} section="data" settings={data.settings} run={run} />
                  <LazyWorkspace key={route}>
                    <Suspense fallback={<p role="status">正在加载数据与备份…</p>}>
                      <DataTransferPanel changed={async settingsImported => {
                        await refresh();
                        if (settingsImported) setSettingsRevision(value => value + 1);
                      }} />
                      <BackupPanel dialog={Dialog} />
                    </Suspense>
                  </LazyWorkspace>
                </>}
                {section==="about" && <BuildInfoPanel build={data.build} frontend={version} />}
              </>}

            </>
          )}
          <footer className="page-footer">
            <span>
              <Database size={13} />
              SQLite · {workspacePollInterval(page) ? "每 15 秒刷新当前页面" : current.id==="requests" ? "近期请求每 2 秒刷新" : "按需加载，可手动刷新"}
            </span>
            <span className="workspace-version" title={`前端 v${version}\n${buildDescription(data?.build)}`}>
              {data?.build ? <><i aria-hidden="true" />后端 v{data.build.version}{data.build.modified && "*"}</> : "后端未确认"}
            </span>
          </footer>
        </div>
      </main>
      {accountEdit && (
        <AccountForm
          row={accountEdit === "new" ? undefined : accountEdit}
          close={() => setAccountEdit(null)}
          saved={refresh}
        />
      )}
      {channelEdit && data && (
        <ChannelForm
          row={channelEdit === "new" ? undefined : channelEdit}
          showModels={showChannelModels}
          accounts={data.accounts}
          initialAccount={
            channelEdit === "new" ? newChannelAccount || undefined : undefined
          }
          close={() => setChannelEdit(null)}
          saved={refresh}
        />
      )}
      {generateModels && data && (
        <Dialog
          title="从渠道生成模型路由"
          close={() => setGenerateModels(false)}
        >
          <GenerateModels
            channels={data.channels}
            accounts={data.accounts}
            close={() => setGenerateModels(false)}
            synced={async (count) => {
              await refresh();
              setMessage(`已同步 ${count} 条渠道的所选模型`);
            }}
            generated={async (result) => {
              await refresh();
              setMessage(
                `已新增 ${result.created_models} 个模型、${result.added_routes} 条路由，${result.existing_routes} 条已存在${result.failures.length ? `，${result.failures.length} 条渠道需要检查` : ""}`,
              );
            }}
          />
        </Dialog>
      )}
      {priceSyncResult && (
        <Dialog title="模型价格同步结果" close={() => setPriceSyncResult(null)}>
          <p className="price-sync-summary">
            已同步 {priceSyncResult.synced} 个模型 · 手动计价 {priceSyncResult.manual} 个 · 未匹配 {priceSyncResult.unmatched.length} 个
          </p>
          <p className="field-hint">
            同步时间 {date(priceSyncResult.synced_at)}。来源：{priceSyncResult.source}。优先使用渠道所属站点报价，公共价格会标为参考价。
            <span>支持上游站点、Models.dev、LiteLLM 和 OpenRouter。</span>
          </p>
          {priceSyncResult.unmatched.length > 0 && (
            <ul className="price-unmatched-list">
              {priceSyncResult.unmatched.map(item => <li key={item.id}><strong>{item.name}</strong><span>{item.reason}</span></li>)}
            </ul>
          )}
          {!!priceSyncResult.warnings?.length && (
            <details className="price-source-warnings"><summary>部分价格来源暂不可用（{priceSyncResult.warnings.length}）</summary>
              {priceSyncResult.warnings.map((warning) => <p key={warning}>{warning}</p>)}
            </details>
          )}
          <div className="form-footer"><button className="primary" onClick={() => setPriceSyncResult(null)}>完成</button></div>
        </Dialog>
      )}
      {importAccount && (
        <Dialog
          title={`${importAccount.name} · 导入转发渠道`}
          close={() => setImportAccount(null)}
        >
          <ImportChannels
            account={importAccount}
            close={() => setImportAccount(null)}
            imported={async (result) => {
              await refresh();
              setMessage(
                `已导入 ${result.created.length} 条渠道，${result.existing.length} 条已存在`,
              );
              navigate(`accounts/${importAccount.id}/channels`);
              setImportAccount(null);
            }}
          />
        </Dialog>
      )}
      {detail && (
        <AccountDetail account={detail} close={() => setDetail(null)} />
      )}
    </div>
  );
}

function SettingsForm({
  settings,
  run,
  section,
}: {
  settings: Settings;
  section: SettingsSection;
  run: (f: () => Promise<unknown>, s?: string) => Promise<void>;
}) {
  const [form, setForm] = useState({
    ...settings,
  });
  const [busy, setBusy] = useState(false);
  const set = (key: string, value: unknown) =>
    setForm((previous) => ({ ...previous, [key]: value }));
  const setRuntime = (key: keyof RuntimeOptions, value: unknown) => setForm(previous => ({ ...previous, runtime: { ...previous.runtime, [key]: value } }));
  return (
    <form
      className="panel settings-panel runtime-settings-panel"
      onSubmit={async (e) => {
        e.preventDefault();
        setBusy(true);
        await run(async()=>{const current=await api<Settings>("/settings");const next=settingsSection(current,form,section);await api("/settings","PUT",next);setForm(next);}, "系统设置已保存");
        setBusy(false);
      }}
    >
      <div className="panel-heading">
        <div>
          <h2 className="icon-heading"><Settings2 size={18} aria-hidden="true" />{section==="runtime" ? "网关与采集运行参数" : section==="notifications" ? "告警阈值与通知默认值" : "历史与摘要保留"}</h2>
          <p>{section==="runtime" ? "调整转发超时、采集并发与同步周期。" : section==="notifications" ? "调整告警门槛、同类告警冷却与新渠道默认重试次数。" : "调整保存期限，缩短期限会自动清理超期数据。"}</p>
        </div>
      </div>
      <div className="settings-fields">
        {section==="notifications" && <details open className="runtime-options"><summary><BellRing size={15} aria-hidden="true" />告警阈值与重试默认值</summary>
          <div className="form-grid">{([
            ["rate_change_percent", "倍率变动通知门槛（%）", 0, 10000], ["subscription_low_percent", "订阅剩余比例阈值（%）", 1, 100], ["subscription_expiry_hours", "订阅临近到期（小时）", 1, 8760], ["notification_retries", "新通知渠道默认尝试次数", 1, 30],
          ] as const).map(([key, label, min, max]) => <Field label={label} key={key}><input required type="number" min={min} max={max} step={key === "rate_change_percent" ? "any" : "1"} value={form.runtime[key]} onChange={event => setRuntime(key, Number(event.target.value))} /></Field>)}</div>
          <p className="field-hint">倍率门槛仅影响推送，真实变化仍记入本地历史；分组新增和移除始终符合倍率通知门槛。</p>
        </details>}
        {section==="runtime" && <details open className="runtime-options"><summary><Timer size={15} aria-hidden="true" />转发超时与采集并发</summary><div className="form-grid">{([
          ["first_output_seconds", "等待首个有效输出（秒）", 1, 3600], ["stream_idle_seconds", "流无数据超时（秒）", 1, 3600], ["request_timeout_seconds", "整次请求总时间上限（秒）", 1, 10800], ["max_attempts", "整次请求最多尝试次数", 1, 32], ["monitor_concurrency", "账户采集并发数", 1, 8],
        ] as const).map(([key, label, min, max]) => <Field label={label} key={key}><input required type="number" min={min} max={max} value={form.runtime[key]} onChange={event => setRuntime(key, Number(event.target.value))} /></Field>)}</div><p className="field-hint">流式开始输出后按无数据超时和整次请求总时间上限控制；客户端取消请求后停止后续尝试。</p></details>}
        {section==="data" && <details open className="runtime-options"><summary><History size={15} />排障摘要保留</summary><div className="form-grid"><Field label="保留天数（1–90）"><input type="number" min="1" max="90" required value={form.runtime.request_digest_days || 7} onChange={event => setRuntime("request_digest_days", Number(event.target.value))} /></Field><Field label="最多条数（1–100000）"><input type="number" min="1" max="100000" required value={form.runtime.request_digest_limit || 5000} onChange={event => setRuntime("request_digest_limit", Number(event.target.value))} /></Field></div><p className="field-hint">摘要仅含请求元数据与固定诊断分类，不保存正文或上游错误原文；同时受天数与条数限制，自动清理不改变用量及预算。</p></details>}
        {section==="runtime" && <details open className="runtime-options"><summary><RefreshCw size={15} aria-hidden="true" />定时价格同步与模型发现</summary><div className="form-grid">
          <Field label="价格同步周期（小时）" hint="0 表示关闭，手动价格保持不变。"><input required type="number" min="0" max="720" value={form.runtime.price_sync_hours} onChange={event => setRuntime("price_sync_hours", Number(event.target.value))} /></Field>
          <Field label="模型发现周期（小时）" hint="0 表示关闭，发现结果在渠道中预览，确认同步后修改已选模型。"><input required type="number" min="0" max="720" value={form.runtime.model_sync_hours} onChange={event => setRuntime("model_sync_hours", Number(event.target.value))} /></Field>
        </div>{settings.sync_tasks?.filter(task => task.name === "prices" || task.name === "models").map(task => <p className="field-hint" key={task.name}>{task.name === "prices" ? "价格同步" : "模型发现"}：{task.started_at && !task.finished_at ? "正在运行" : task.summary || "尚未执行"} · 上次成功 {date(task.last_success_at)}{task.error && ` · ${task.error}`}</p>)}</details>}
        <div className="form-grid">
          {section==="notifications" && <Field label="同类告警冷却（分钟）">
            <input
              required
              type="number"
              min="1"
              max="10080"
              value={form.alert_cooldown_minutes}
              onChange={(e) =>
                set("alert_cooldown_minutes", Number(e.target.value))
              }
            />
          </Field>}
          {section==="data" && <><Field label="监控快照与告警保留天数">
            <input
              required
              type="number"
              min="1"
              max="365"
              value={form.retention_days}
              onChange={(e) => set("retention_days", Number(e.target.value))}
            />
          </Field>
          <Field label="用量统计保留天数" hint="按小时、日期及渠道/模型汇总请求量、Token、费用与性能，默认 365 天。">
            <input required type="number" min="1" max="365" value={form.request_summary_retention_days} onChange={event => set("request_summary_retention_days", Number(event.target.value))} />
          </Field></>}
        </div>
        {section==="data" && <div className="settings-notes">
          <p className="field-hint">用量统计按北京时间自然日保留，包含当天，每小时自动清理。缩短周期后，超期统计会自动删除。</p>
          <p className="field-hint">近期请求和正文仅缓存在内存中，最多 50 条已结束请求、32 MiB，重启后清空；进行中请求另计。</p>
        </div>}
        {section==="notifications" && <p className="field-hint">通知失败按各渠道设置独立重试；修改默认值仅影响新建渠道。</p>}
      </div>
      <div className="form-footer">
        <Button busy={busy} className="primary" type="submit">
          保存设置
        </Button>
      </div>
    </form>
  );
}

createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
);
