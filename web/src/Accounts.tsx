import React, { useEffect, useState } from "react";
import { Activity, ArrowUpDown, ChevronDown, ChevronRight, CircleHelp, ExternalLink, History, Pause, Pencil, Play, SearchX, Server, Trash2 } from "lucide-react";
import { accountKindNames, api, type Account, type AccountRow, type AnnouncementPage, type ChannelRow, type UpstreamRate } from "./api";
import AccountCollection from "./AccountCollection";
import AccountLogo from "./AccountLogo";
import AccountLogoEditor from "./AccountLogoEditor";
import AccountTokenField from "./AccountTokenField";
import { AnnouncementList } from "./MonitorActivity";
import { Badge, Button, ConfirmDialog, Dialog, Empty, Field, SearchInput } from "./WorkspaceControls";
import { yuan } from "./cny";
import { financialAmount } from "./WorkspaceStats";
import { date, multiplier, relativeTime } from "./workspaceFormat";

type MonitorAccount = (account: Account, enabled: boolean) => Promise<void>;

function accountRates(account: Account): UpstreamRate[] {
  try {
    const groups = JSON.parse(account.rates || "null")?.groups;
    if (Array.isArray(groups)) {
      return groups.sort(
        (a: UpstreamRate, b: UpstreamRate) =>
          (a.multiplier ?? Infinity) - (b.multiplier ?? Infinity) ||
          a.group.localeCompare(b.group, "zh-CN"),
      );
    }
  } catch {
    /* 尚未采集或旧快照按空列表显示。 */
  }
  return [];
}

function AccountGroups({ account }: { account: Account }) {
  const [expanded, setExpanded] = useState(false);
  const rates = accountRates(account);
  const visible = expanded ? rates : rates.slice(0, 4);
  return (
    <section
      className="account-groups"
      aria-label={`${account.name}的上游分组`}
    >
      <div className="account-groups-heading">
        <span>{rates.length ? `${rates.length} 个分组` : "暂无上游分组"}</span>
        {rates.length > 0 && (
          <button
            type="button"
            className="text-button account-groups-toggle"
            aria-label={`${expanded ? "收起" : "展开"} ${account.name} 的全部分组`}
            aria-expanded={expanded}
            aria-controls={`account-${account.id}-groups`}
            onClick={() => setExpanded(!expanded)}
          >
            {expanded ? "收起" : "展开全部"}
            <ChevronDown size={14} />
          </button>
        )}
      </div>
      <div className="account-groups-list" data-expanded={expanded} id={`account-${account.id}-groups`}>
        {visible.map((rate) => (
          <span
            className={`upstream-group${rate.multiplier == null ? " unknown" : ""}`}
            key={rate.group_id}
            title={`${rate.group}\n基础倍率：${multiplier(rate.base_multiplier)}；实际倍率：${multiplier(rate.multiplier)}`}
          >
            <span>{rate.group}</span>
            <strong>{multiplier(rate.multiplier)}</strong>
          </span>
        ))}
      </div>
    </section>
  );
}

function AccountSections({ rows, limit, children }: {
  rows: AccountRow[];
  limit?: number;
  children: (row: AccountRow) => React.ReactNode;
}) {
  return <div className="account-sections">{[true, false].map(enabled => {
    const accounts = rows.filter(row => row.account.enabled === enabled);
    const title = enabled ? "正在监控" : "已停止监控";
    return <section key={String(enabled)} className="account-section" aria-label={title}>
      <div className="account-section-heading">
        <h2>
          <span className="account-section-icon" data-tone={enabled ? "balance" : undefined} aria-hidden="true">
            {enabled ? <Activity size={17} /> : <Pause size={17} />}
          </span>
          {title}
        </h2>
        <span className="badge">{accounts.length} 个账户</span>
        <p>{enabled ? "定时采集，关联渠道按各自配置转发。" : "关联渠道与模型路由已暂停，恢复监控后重新可用。"}</p>
      </div>
      {accounts.length ? <div className="account-grid">{accounts.slice(0, limit).map(children)}</div> : <p className="account-section-empty">{enabled ? "暂无正在监控的账户" : "暂无停止监控的账户"}</p>}
      {limit != null && accounts.length > limit && <p className="field-hint">显示前 {limit} 个账户，可在上游账户中查看全部。</p>}
    </section>;
  })}</div>;
}

type AccountAmounts = Pick<Account, "currency" | "balance" | "today_used" | "used" | "cny_rate" | "cny_stale" | "today_cny" | "used_cny">;
function AccountAmount({ row, field }: {
  row: AccountAmounts;
  field: "balance" | "today_used" | "used";
}) {
  const value = row[field];
  const converted = field === "balance"
    ? value != null && row.cny_rate != null ? value * row.cny_rate : null
    : field === "used" ? row.used_cny : row.today_cny;
  return <>{financialAmount(value, row.currency)}{converted != null && <small className="table-sub">≈ {yuan(converted)}{row.cny_stale && "（旧比例）"}</small>}</>;
}

function AccountCard({
  row,
  monitor,
  openDetail,
  actions,
  channelCount,
  openChannels,
}: {
  row: AccountRow;
  monitor: MonitorAccount;
  openDetail: () => void;
  actions?: React.ReactNode;
  channelCount?: number;
  openChannels?: () => void;
}) {
  const account = row.account;
  const issue = account.last_error || account.warnings;
  const [monitorBusy, setMonitorBusy] = useState(false);
  return (
    <article className="account-card" data-monitoring={account.enabled ? "active" : "paused"}>
      <div className="account-card-top">
        <AccountLogo key={account.base_url} account={account} />
        <div className="account-card-name">
          <h3>{account.name}</h3>
          <a className="account-site" href={account.base_url} target="_blank" rel="noreferrer">
            {new URL(account.base_url).host}
          </a>
        </div>
        <div className="account-card-tools">
          <Badge status={account.enabled ? account.status : "paused"} />
          <a
            className="icon-button account-home-link"
            href={account.base_url}
            target="_blank"
            rel="noopener noreferrer"
            aria-label={`打开 ${account.name} 上游主页（新标签页）`}
            title={`打开 ${account.name} 上游主页（新标签页）`}
          >
            <ExternalLink size={16} />
          </a>
        </div>
      </div>
      <dl className="account-balances">
        <div className="account-balance">
          <dt>账户余额{account.currency && ` · ${account.currency}`}</dt>
          <dd className="financial-number" data-negative={account.balance != null && account.balance < 0}><AccountAmount row={account} field="balance" /></dd>
        </div>
        <div>
          <dt>今日消费</dt>
          <dd className="financial-number"><AccountAmount row={account} field="today_used" /></dd>
        </div>
        <div>
          <dt>累计消费</dt>
          <dd className="financial-number"><AccountAmount row={account} field="used" /></dd>
        </div>
      </dl>
      {account.cny_mode && <p className="field-hint">人民币估算 · {account.cny_mode === "manual" ? "手动" : "自动"} · {account.cny_rate == null ? "等待充值比例" : `1 站内美元 ≈ ${yuan(account.cny_rate)}`}{account.cny_stale && (account.cny_rate == null ? " · 获取失败" : " · 比例已过期，沿用旧值")} · 余额按当前比例折算，消费按采集时比例折算</p>}
      <div className="account-meta">
        <span className="account-check-time">
          {account.checked_at ? (
            <>采集于 <time dateTime={account.checked_at} title={date(account.checked_at)}>{relativeTime(account.checked_at)}</time></>
          ) : "尚未采集"}
        </span>
        {openChannels && (
          <button className="text-button" aria-label={`管理 ${account.name} 的渠道`} onClick={openChannels}>
            {channelCount} 条转发渠道 <ChevronRight size={14} aria-hidden="true" />
          </button>
        )}
      </div>
      <AccountGroups account={account} />
      <AccountCollection account={account} />
      {issue && (
        <button
          type="button"
          className="text-button account-issue"
          data-tone={account.last_error ? "danger" : "warning"}
          aria-haspopup="dialog"
          title="查看账户详情"
          onClick={openDetail}
        >
          <span>{issue}</span>
          <ChevronRight size={14} aria-hidden="true" />
        </button>
      )}
      <div className="account-card-bottom">
        <Button
          className="text-button"
          busy={monitorBusy}
          aria-label={`${account.enabled ? "暂停" : "恢复"} ${account.name} 监控`}
          onClick={async () => {
            setMonitorBusy(true);
            try {
              await monitor(account, !account.enabled);
            } finally {
              setMonitorBusy(false);
            }
          }}
        >
          {!monitorBusy &&
            (account.enabled ? <Pause size={14} /> : <Play size={14} />)}
          {account.enabled ? "暂停监控" : "恢复监控"}
        </Button>
        {actions || (
          <button className="text-button" onClick={openDetail}>
            管理
            <ChevronRight size={14} />
          </button>
        )}
      </div>
    </article>
  );
}
export function Accounts({
  rows,
  monitor,
  channels,
  openChannels,
  edit,
  detail,
  importKeys,
  run,
}: {
  rows: AccountRow[];
  monitor: MonitorAccount;
  channels: ChannelRow[];
  openChannels: (account: Account) => void;
  edit: (r: AccountRow) => void;
  detail: (a: Account) => void;
  importKeys: (a: Account) => void;
  run: (f: () => Promise<unknown>, s?: string) => Promise<void>;
}) {
  const [search, setSearch] = useState("");
  const [checking, setChecking] = useState<number | null>(null);
  const [deleting, setDeleting] = useState<Account | null>(null);
  const filtered = rows.filter((r) =>
    `${r.account.name} ${r.account.base_url}`
      .toLowerCase()
      .includes(search.toLowerCase()),
  );
  return (
    <>
      <div className="list-toolbar">
        <SearchInput aria-label="搜索账户" placeholder="搜索名称或站点地址" value={search} onValueChange={setSearch} />
        <span>{rows.length} 个账户</span>
      </div>
      {filtered.length ? (
        <AccountSections rows={filtered}>
          {(row) => (
            <AccountCard
              key={row.account.id}
              row={row}
              monitor={monitor}
              openDetail={() => detail(row.account)}
              channelCount={
                channels.filter(
                  (channel) => channel.channel.account_id === row.account.id,
                ).length
              }
              openChannels={() => openChannels(row.account)}
              actions={
                <div className="account-actions">
                  <div className="inline-actions">
                    <Button
                      className="secondary"
                      busy={checking === row.account.id}
                      onClick={async () => {
                        setChecking(row.account.id);
                        await run(
                          () =>
                            api(`/accounts/${row.account.id}/check`, "POST"),
                          "账户采集完成，请查看状态",
                        );
                        setChecking(null);
                      }}
                    >
                      采集
                    </Button>
                    <button
                      className="secondary"
                      aria-label={`从 ${row.account.name} 导入渠道`}
                      onClick={() => importKeys(row.account)}
                    >
                      导入渠道
                    </button>
                  </div>
                  <div className="inline-actions">
                    <button
                      className="icon-button"
                      aria-label={`查看 ${row.account.name} 详情`}
                      onClick={() => detail(row.account)}
                    >
                      <CircleHelp size={16} />
                    </button>
                    <button
                      className="icon-button"
                      aria-label={`编辑 ${row.account.name}`}
                      onClick={() => edit(row)}
                    >
                      <Pencil size={15} />
                    </button>
                    <button
                      className="icon-button danger"
                      aria-label={`删除 ${row.account.name}`}
                      aria-haspopup="dialog"
                      onClick={() => setDeleting(row.account)}
                    >
                      <Trash2 size={15} />
                    </button>
                  </div>
                </div>
              }
            />
          )}
        </AccountSections>
      ) : (
        <div className="panel">
          <Empty
            title={search ? "没有匹配的账户" : "尚未接入上游账户"}
            icon={search ? <SearchX size={25} aria-hidden="true" /> : <Server size={25} aria-hidden="true" />}
            detail="支持 NewAPI、Sub2API 和积木猫。积木猫使用个人 Key 接入。"
          />
        </div>
      )}
      {deleting && (
        <ConfirmDialog title="删除上游账户" confirmLabel="删除账户" close={() => setDeleting(null)} onConfirm={async () => {
          await api(`/accounts/${deleting.id}`, "DELETE");
          await run(() => Promise.resolve());
        }}>
          <p className="delete-description">确认删除账户“{deleting.name}”及其监控历史？</p>
        </ConfirmDialog>
      )}
    </>
  );
}

const balanceUnits: Record<string, string> = {
  USD: "USD · 美元",
  CNY: "CNY · 人民币",
  EUR: "EUR · 欧元",
  HKD: "HKD · 港币",
  JPY: "JPY · 日元",
  GBP: "GBP · 英镑",
  USDT: "USDT",
  积分: "积分",
};

const brickCatURL = "https://aibrickcat.com";

export function AccountForm({
  row,
  close,
  saved,
}: {
  row?: AccountRow;
  close: () => void;
  saved: () => Promise<void>;
}) {
  const formID = React.useId();
  const [form, setForm] = useState(() => ({
    name: "",
    kind: "newapi",
    base_url: "",
    enabled: true,
    use_proxy: false,
    auth_mode: "token",
    username: "",
    user_id: "",
    currency: "USD",
    cny_mode: "",
    cny_rate: null,
    payment_currency: "",
    quota_per_unit: 500000,
    low_balance: 0,
    block_empty: false,
    interval_seconds: 300,
    ...row?.account,
    token: "",
    refresh_token: "",
    password: "",
    login_extra: "",
    clear_login_extra: false,
  }));
  const [customCurrency, setCustomCurrency] = useState(() =>
    !Object.keys(balanceUnits).includes(row?.account.currency ?? "USD"),
  );
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const brickCat = form.kind === "aibrickcat";
  const hasToken = row?.has_token && row.account.kind === form.kind &&
    row.account.auth_mode === form.auth_mode && row.account.username === form.username &&
    row.account.base_url === form.base_url.trim().replace(/\/+$/, "");
  function changeKind(kind: string) {
    const toBrickCat = kind === "aibrickcat";
    if (!brickCat && !toBrickCat) {
      set("kind", kind);
      return;
    }
    setForm(previous => ({
      ...previous,
      kind,
      base_url: toBrickCat ? brickCatURL : "",
      auth_mode: "token",
      cny_mode: toBrickCat && previous.cny_mode === "auto" ? "" : previous.cny_mode,
      token: "", refresh_token: "", user_id: "", username: "", password: "", login_extra: "", clear_login_extra: false,
    }));
    setError("");
  }
  const tokenPairError = form.auth_mode === "token" && form.kind === "sub2api" && form.refresh_token.trim() && !form.token.trim()
    ? "请同时填写新的 Access Token，以保存这组 Refresh Token。" : "";
  const set = (key: string, value: unknown) =>
    setForm((previous) => ({ ...previous, [key]: value }));
  return (
    <Dialog title={row ? "编辑上游账户" : "接入上游账户"} close={close} className="account-dialog">
      <div className="account-dialog-scroll">
      {row && <AccountLogoEditor account={row.account} />}
      <form
        id={formID}
        onSubmit={async (e) => {
          e.preventDefault();
          if (tokenPairError) { setError(tokenPairError); return; }
          setBusy(true);
          setError("");
          try {
            await api(
              row ? `/accounts/${row.account.id}` : "/accounts",
              row ? "PUT" : "POST",
              { ...form, cny_mode: form.currency === "USD" ? form.cny_mode : "",
                payment_currency: form.cny_mode === "auto" && form.currency === "USD" ? form.payment_currency : "",
                cny_rate: form.cny_mode === "manual" ? form.cny_rate : null },
            );
            await saved();
            close();
          } catch (e) {
            setError((e as Error).message);
          } finally {
            setBusy(false);
          }
        }}
      >
        <div className="form-grid">
          <Field label="账户名称">
            <input
              autoFocus
              required
              value={form.name}
              onChange={(e) => set("name", e.target.value)}
              placeholder="例如 主力上游"
            />
          </Field>
          <Field label="站点类型">
            <select
              value={form.kind}
              onChange={(e) => changeKind(e.target.value)}
            >
              {Object.entries(accountKindNames).map(([id, name]) => <option key={id} value={id}>{name}</option>)}
            </select>
          </Field>
          <div className="full">
            <Field
              label="站点地址"
              hint="填写站点根地址，例如 https://api.example.com"
            >
              <input
                required
                type="url"
                value={form.base_url}
                onChange={(e) => set("base_url", e.target.value)}
                placeholder="https://"
              />
            </Field>
          </div>
          {!brickCat && <Field label="认证方式">
            <select
              value={form.auth_mode}
              onChange={(e) => set("auth_mode", e.target.value)}
            >
              <option value="token">账户访问令牌</option>
              <option value="password">账号与密码</option>
            </select>
          </Field>}
          {form.kind === "newapi" && (
            <Field label="NewAPI 用户 ID">
              <input
                value={form.user_id}
                onChange={(e) => set("user_id", e.target.value)}
                placeholder="站点要求时填写"
              />
            </Field>
          )}
          {form.auth_mode === "token" ? (
            <>
              <div className="full">
                <AccountTokenField
                  key={`${form.kind}-${hasToken}`}
                  label={
                    brickCat ? "个人 Key" : form.kind === "sub2api" ? "Access Token" : "账户访问令牌"
                  }
                  hint={
                    brickCat
                      ? `${hasToken ? "已保存，留空保留。" : ""}填写以 uak_ 开头的个人接口密钥。查询和导入只需只读权限，生成新密钥需开启「Key 写权限」。`
                      : hasToken
                        ? "已保存，留空保留。请使用后台账户令牌。"
                        : "使用站点后台账户令牌。转发 API Key 在渠道中配置。"
                  }
                  accountId={row?.account.id}
                  field="token"
                  hasSaved={hasToken}
                  required={!hasToken}
                  disabled={busy}
                  value={form.token}
                  onChange={value => set("token", value)}
                />
              </div>
              {form.kind === "sub2api" && (
                <div className="full">
                  <AccountTokenField
                    label="Refresh Token"
                    hint={
                      row?.has_refresh_token
                        ? "已保存，两个令牌均留空时保留。填写新 Refresh Token 时请同时填写对应的 Access Token。"
                        : "可选，用于 Access Token 过期后自动续期。填写时请同时填写对应的 Access Token。"
                    }
                    accountId={row?.account.id}
                    field="refresh_token"
                    hasSaved={row?.has_refresh_token}
                    disabled={busy}
                    value={form.refresh_token}
                    onChange={value => set("refresh_token", value)}
                    validationError={tokenPairError}
                  />
                  <p className="field-hint">
                    {form.token.trim() && !form.refresh_token.trim() && row?.has_refresh_token
                      ? "保存后将清除旧 Refresh Token；如需自动续期，请同时填写配套的新 Refresh Token。"
                      : "单独更换 Access Token 会清除旧 Refresh Token。"}
                  </p>
                </div>
              )}
            </>
          ) : (
            <>
              <Field
                label={form.kind === "sub2api" ? "登录邮箱" : "登录用户名"}
              >
                <input
                  required
                  autoComplete="off"
                  value={form.username}
                  onChange={(e) => set("username", e.target.value)}
                />
              </Field>
              <Field
                label="登录密码"
                hint={
                  row?.has_password
                    ? "已保存，留空保留"
                    : "需要验证码或二步验证的站点请使用令牌"
                }
              >
                <input
                  type="password"
                  autoComplete="new-password"
                  required={!row?.has_password}
                  value={form.password}
                  onChange={(e) => set("password", e.target.value)}
                />
              </Field>
              <div className="full">
                <Field label="登录附加参数（JSON）" hint={row?.has_login_extra ? "已加密保存，留空保留。填写新 JSON 可替换。" : "仅填写站点要求的附加字段；用户名、邮箱和密码仍使用上方填写的值。"}>
                  <textarea value={form.login_extra} onChange={event => set("login_extra", event.target.value)} placeholder={'{"custom_field":"value"}'} rows={3} />
                </Field>
                {row?.has_login_extra && <label className="checkbox"><input type="checkbox" checked={form.clear_login_extra} onChange={event => set("clear_login_extra", event.target.checked)} />清除已保存的附加参数</label>}
              </div>
            </>
          )}
          <Field label="余额单位" hint={brickCat ? "按积木猫显示的余额单位设置，低余额告警使用此单位。" : "标准 NewAPI 和 Sub2API 均选 USD。低余额告警仍按此单位计算。"}>
            <select
              value={customCurrency ? "__custom__" : form.currency}
              onChange={event => {
                const value = event.target.value;
                setCustomCurrency(value === "__custom__");
                set("currency", value === "__custom__" ? "" : value);
              }}
            >
              {Object.entries(balanceUnits).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
              <option value="__custom__">自定义单位…</option>
            </select>
          </Field>
          {customCurrency && <Field label="自定义余额单位"><input required maxLength={20} value={form.currency} onChange={event => set("currency", event.target.value)} placeholder="例如 额度" /></Field>}
          {form.currency === "USD" && <>
            <Field label="人民币成本换算" hint="只用于成本估算，不改变渠道倍率和密钥预算。">
              <select value={form.cny_mode} onChange={event => { set("cny_mode", event.target.value); set("payment_currency", ""); }}>
                <option value="">关闭</option>
                <option value="manual">手动设置</option>
                {!brickCat && <option value="auto">自动获取充值比例</option>}
              </select>
            </Field>
            {form.cny_mode === "manual" && <Field label="每 1 站内美元的人民币成本" hint="实付人民币 ÷ 到账额度。例如 100 元到账 100 美元填 1，720 元到账 100 美元填 7.2。">
              <input required type="number" step="any" min="0.000001" max="1000000" value={form.cny_rate ?? ""} onChange={event => set("cny_rate", event.target.value === "" ? null : Number(event.target.value))} />
            </Field>}
            {form.cny_mode === "auto" && <Field label="充值支付币种" hint={`采集时读取${form.kind === "newapi" ? " NewAPI 基础充值单价" : " Sub2API 余额充值倍率的倒数"}。不含折扣、赠金及手续费，其他币种请手动设置。`}>
              <select required value={form.payment_currency} onChange={event => set("payment_currency", event.target.value)}>
                <option value="">请选择</option><option value="CNY">确认以人民币充值</option>
              </select>
            </Field>}
          </>}
          <Field label="余额阈值（低于此值发告警，0 = 不告警）">
            <input
              required
              type="number"
              min="0"
              step="any"
              value={form.low_balance}
              onChange={(e) => set("low_balance", Number(e.target.value))}
            />
          </Field>
          {form.kind === "newapi" && (
            <Field label="每单位原始配额" hint="按站点实际 quota 换算配置">
              <input
                required
                type="number"
                min="1"
                value={form.quota_per_unit}
                onChange={(e) => set("quota_per_unit", Number(e.target.value))}
              />
            </Field>
          )}
          <Field label="采集间隔（秒）">
            <input
              required
              type="number"
              min="30"
              max="86400"
              value={form.interval_seconds}
              onChange={(e) => set("interval_seconds", Number(e.target.value))}
            />
          </Field>
          <label className="checkbox full">
            <input
              type="checkbox"
              checked={form.enabled}
              onChange={(e) => set("enabled", e.target.checked)}
            />
            启用定时采集
          </label>
          <label className="checkbox full">
            <input type="checkbox" checked={form.use_proxy} onChange={e => set("use_proxy", e.target.checked)} />
            {brickCat ? "使用全局代理（账户采集、密钥读取与创建）" : "使用全局代理（登录、令牌续期与账户采集）"}
          </label>
          <label className="checkbox full">
            <input
              type="checkbox"
              checked={form.block_empty}
              onChange={(e) => set("block_empty", e.target.checked)}
            />
            最新余额确认耗尽时暂停关联渠道转发
          </label>
        </div>
        {error && (
          <p className="form-error" role="alert">
            {error}
          </p>
        )}
      </form>
      </div>
        <div className="form-footer">
          <button type="button" className="secondary" onClick={close}>
            取消
          </button>
          <Button className="primary" busy={busy} disabled={!!tokenPairError} type="submit" form={formID}>
            保存账户
          </Button>
        </div>
    </Dialog>
  );
}

export function AccountDetail({
  account,
  close,
}: {
  account: Account;
  close: () => void;
}) {
  const [tab, setTab] = useState("history");
  const [history, setHistory] = useState<
    (AccountAmounts & Pick<Account, "id" | "status"> & { created_at: string })[]
  >([]);
  const [error, setError] = useState("");
  const [announcements, setAnnouncements] = useState<AnnouncementPage | null>(null);
  useEffect(() => {
    api<typeof history>(`/accounts/${account.id}/history`)
      .then(setHistory)
      .catch((e) => setError(e.message));
  }, [account.id]);
  useEffect(() => {
    if (tab !== "announcements") return;
    const controller = new AbortController();
    api<AnnouncementPage>(`/announcements?account_id=${account.id}&page_size=200`, "GET", undefined, controller.signal)
      .then(value => { if (!controller.signal.aborted) setAnnouncements(value); })
      .catch(error => { if (!controller.signal.aborted) setError(error.message); });
    return () => controller.abort();
  }, [account.id, account.announcements, tab]);
  const raw =
    tab === "rates"
      ? account.rates
      : tab === "subscriptions"
        ? account.subscriptions
        : account.announcements;
  let pretty = raw;
  const rates = accountRates(account);
  try {
    pretty = JSON.stringify(JSON.parse(raw || "null"), null, 2);
  } catch {
    /* 显示站点返回的原文。 */
  }
  return (
    <Dialog title={account.name} close={close}>
      {account.last_error && <p className="card-error">{account.last_error}</p>}
      {account.warnings && <p className="card-warning">{account.warnings}</p>}
      <div className="balance-period account-detail-tabs" role="group" aria-label="账户详情分类">
        {[
          ["history", "余额历史"],
          ["rates", "倍率"],
          ["subscriptions", "订阅"],
          ["announcements", "公告"],
        ].filter(([id]) => {
          if (account.kind === "aibrickcat" && (id === "subscriptions" || id === "announcements")) return !!account[id];
          return true;
        }).map(([id, label]) => (
          <button
            key={id}
            aria-pressed={tab === id}
            onClick={() => setTab(id)}
          >
            {label}
          </button>
        ))}
      </div>
      {error && <p className="form-error">{error}</p>}
      {tab === "history" ? (
        <div className="table-scroll detail-history">
          <table>
            <thead>
              <tr>
                <th>采集时间</th>
                <th className="amount-column">余额</th>
                <th className="amount-column">当日消费</th>
                <th className="amount-column">累计消费</th>
                <th>状态</th>
              </tr>
            </thead>
            <tbody>
              {history.map((row) => (
                <tr key={row.id}>
                  <td>{date(row.created_at)}</td>
                  <td className="financial-number amount-column">
                    <AccountAmount row={row} field="balance" />
                  </td>
                  <td className="financial-number amount-column"><AccountAmount row={row} field="today_used" /></td>
                  <td className="financial-number amount-column"><AccountAmount row={row} field="used" /></td>
                  <td>
                    <Badge status={row.status} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {history.length === 0 && <Empty title="暂无采集记录" icon={<History size={25} aria-hidden="true" />} />}
        </div>
      ) : tab === "rates" ? (
        <div className="table-scroll detail-history">
          {rates.length ? (
            <table>
              <thead>
                <tr>
                  <th>上游分组</th>
                  <th>基础倍率</th>
                  <th>实际倍率</th>
                </tr>
              </thead>
              <tbody>
                {rates.map((rate) => (
                  <tr key={rate.group_id}>
                    <td>{rate.group}</td>
                    <td>{multiplier(rate.base_multiplier)}</td>
                    <td>
                      <strong>{multiplier(rate.multiplier)}</strong>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          ) : (
            <Empty
              title="暂无倍率数据"
              icon={<ArrowUpDown size={25} aria-hidden="true" />}
              detail="采集账户后可查看上游分组倍率。"
            />
          )}
        </div>
      ) : (
        tab === "announcements" ? <><AnnouncementList rows={announcements?.items || []} dialog={Dialog} />{announcements && announcements.total > announcements.items.length && <p className="field-hint">此处显示前 200 条，全部公告可在“上游公告”中按账户筛选查看。</p>}</> : <pre className="data-view">{pretty || "暂无采集数据"}</pre>
      )}
    </Dialog>
  );
}
