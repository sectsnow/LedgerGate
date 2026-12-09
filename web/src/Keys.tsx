import { useState } from "react";
import { KeyRound, Plus, ShieldCheck } from "lucide-react";
import { api, type Data, type Key } from "./api";
import ClientSetup from "./ClientSetup";
import CopyButton from "./CopyButton";
import KeyModelPicker from "./KeyModelPicker";
import KeyRegionPicker from "./KeyRegionPicker";
import KeyUsagePanel, { KeyBudgetStatus } from "./KeyUsagePanel";
import { budgetMicros } from "./moneyInput";
import { Button, ConfirmDialog, Dialog, Empty, Field } from "./WorkspaceControls";
import { date } from "./workspaceFormat";

const money = (value: number | null) =>
  value == null
    ? "—"
    : value.toLocaleString("zh-CN", {
        minimumFractionDigits: 2,
        maximumFractionDigits: 4,
      });

export default function Keys({
  data,
  run,
}: {
  data: Data;
  run: (f: () => Promise<unknown>, s?: string) => Promise<void>;
}) {
  const [name, setName] = useState("");
  const [secret, setSecret] = useState("");
  const [busy, setBusy] = useState(false);
  const [editing, setEditing] = useState<Key | null>(null);
  const [usageKey, setUsageKey] = useState<Key | null>(null);
  const [revoking, setRevoking] = useState<Key | null>(null);
  return (
    <>
      <div className="panel key-create">
        <div>
          <h2 className="icon-heading"><KeyRound size={18} aria-hidden="true" />创建网关密钥</h2>
          <p>客户端使用网关密钥调用已配置的统一模型。</p>
        </div>
        <form
          onSubmit={async (e) => {
            e.preventDefault();
            setBusy(true);
            await run(async () => {
              const result = await api<{ token: string }>("/keys", "POST", {
                name,
              });
              setSecret(result.token);
              setName("");
            }, "密钥已创建");
            setBusy(false);
          }}
        >
          <input
            aria-label="密钥名称"
            required
            maxLength={100}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="例如 Claude Code / 个人应用"
          />
          <Button className="primary" busy={busy} type="submit">
            <Plus size={16} />
            创建密钥
          </Button>
        </form>
      </div>
      <div className="panel gateway-key-panel">
        <div className="panel-heading">
          <h2 className="icon-heading"><ShieldCheck size={18} aria-hidden="true" />访问凭据</h2>
          <div className="inline-actions gateway-key-endpoint">
            <code>{location.origin}/v1</code>
            <CopyButton text={`${location.origin}/v1`} label="复制地址" />
            <button className="text-button" type="button" onClick={() => {
              const setup = document.getElementById("client-setup");
              setup?.scrollIntoView({ block: "start" });
              setup?.focus({ preventScroll: true });
            }}>接入助手</button>
          </div>
        </div>
        {!data.keys.length ? (
          <Empty title="尚未创建网关密钥" icon={<KeyRound size={25} aria-hidden="true" />} />
        ) : (
          <div className="table-scroll">
            <table>
              <thead>
                <tr>
                  <th>名称</th>
                  <th>密钥前缀</th>
                  <th>创建时间</th>
                  <th>用量与限制</th>
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {data.keys.map((key) => (
                  <tr key={key.id}>
                    <td>
                      <strong>{key.name}</strong>
                    </td>
                    <td>
                      <code>{key.prefix}••••••••</code>
                    </td>
                    <td>{date(key.created_at)}</td>
                    <td>
                      <strong><span className="financial-number">${money((key.used_micros || 0) / 1e6)}</span> / {key.budget_micros == null ? "不限预算" : <span className="financial-number">${money(key.budget_micros / 1e6)}</span>}</strong>
                      <KeyBudgetStatus item={key} />
                      <small className="table-sub">{key.enabled ? key.expires_at && new Date(key.expires_at).getTime() <= Date.now() ? "已到期" : "已启用" : "已停用"}{key.expires_at && ` · 到期 ${date(key.expires_at)}`}</small>
                      <small className="table-sub">{key.allowed_models?.length ? `可用模型：${key.allowed_models.join("、")}` : "全部模型"}</small>
                      {key.ip_mode && <small className="table-sub">{key.ip_mode === "allow" ? "仅允许指定 IP 或区域" : "禁止指定 IP 或区域"}</small>}
                    </td>
                    <td>
                      <div className="inline-actions">
                        <button className="text-button" onClick={() => setEditing(key)}>编辑限制</button>
                        <button className="text-button" onClick={() => setUsageKey(key)}>用量历史</button>
                        <span
                          title={
                            key.can_copy
                              ? undefined
                              : "旧密钥仅保存摘要，无法恢复完整内容，请创建新密钥"
                          }
                        >
                          <CopyButton
                            label="复制密钥"
                            disabled={!key.can_copy}
                            text={async () => {
                              const result = await api<{ token: string }>(
                                `/keys/${key.id}/copy`,
                                "POST",
                              );
                              return result.token;
                            }}
                          />
                        </span>
                        <button
                          className="text-button danger"
                          aria-haspopup="dialog"
                          onClick={() => setRevoking(key)}
                        >
                          撤销
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
      <ClientSetup keys={data.keys} groups={data.groups} channels={data.channels} />
      {revoking && (
        <ConfirmDialog title="撤销网关密钥" confirmLabel="撤销密钥" close={() => setRevoking(null)} onConfirm={async () => {
          await api(`/keys/${revoking.id}`, "DELETE");
          await run(() => Promise.resolve());
        }}>
          <p className="delete-description">确认撤销密钥“{revoking.name}”？使用此密钥的客户端将无法继续访问。</p>
        </ConfirmDialog>
      )}
      {usageKey && <Dialog title={`${usageKey.name} · 周期用量`} close={() => setUsageKey(null)}><KeyUsagePanel item={usageKey} /></Dialog>}
      {editing && <KeyControls item={editing} availableModels={data.groups.map(group => group.name)} close={() => setEditing(null)} saved={async () => { await run(async () => {}); }} />}
      {secret && (
        <Dialog title="保存你的网关密钥" close={() => setSecret("")}>
          <p className="field-hint">
            请保存到客户端配置中，之后也可在密钥列表中复制。
          </p>
          <div className="secret-box">
            <textarea aria-label="完整网关密钥" readOnly value={secret} />
            <CopyButton text={secret} label="复制密钥" />
          </div>
          <div className="form-footer">
            <button className="primary" onClick={() => setSecret("")}>
              已保存
            </button>
          </div>
        </Dialog>
      )}
    </>
  );
}
function KeyControls({ item, availableModels, close, saved }: { item: Key; availableModels: string[]; close: () => void; saved: () => Promise<void> }) {
  const [name, setName] = useState(item.name);
  const [enabled, setEnabled] = useState(item.enabled);
  const [models, setModels] = useState(item.allowed_models || []);
  const [ipMode, setIPMode] = useState(item.ip_mode || "");
  const [ipRanges, setIPRanges] = useState((item.ip_ranges || []).join("\n"));
  const [ipRegions, setIPRegions] = useState(item.ip_regions || []);
  const [expiry, setExpiry] = useState(item.expires_at ? new Date(new Date(item.expires_at).getTime() + 8 * 3600000).toISOString().slice(0, 10) : "");
  const [budget, setBudget] = useState(item.budget_micros == null ? "" : (item.budget_micros / 1e6).toString());
  const [daily, setDaily] = useState(item.daily_budget_micros == null ? "" : (item.daily_budget_micros / 1e6).toString());
  const [monthly, setMonthly] = useState(item.monthly_budget_micros == null ? "" : (item.monthly_budget_micros / 1e6).toString());
  const [concurrent, setConcurrent] = useState(item.max_concurrent || 0), [rpm, setRPM] = useState(item.requests_per_minute || 0);
  const [busy, setBusy] = useState(false), [error, setError] = useState("");
  return <Dialog title="编辑网关密钥限制" close={close}><form onSubmit={async event => {
    event.preventDefault(); setError(""); setBusy(true);
    try {
      await api(`/keys/${item.id}`, "PUT", { name, enabled, allowed_models: models, expires_at: expiry ? new Date(`${expiry}T23:59:59.999+08:00`).toISOString() : null, budget_micros: budgetMicros(budget), daily_budget_micros: budgetMicros(daily), monthly_budget_micros: budgetMicros(monthly), max_concurrent: concurrent, requests_per_minute: rpm, ip_mode: ipMode, ip_ranges: ipRanges.split(/[\n,，]+/).map(value => value.trim()).filter(Boolean), ip_regions: ipRegions });
      await saved(); close();
    } catch (error) { setError((error as Error).message); } finally { setBusy(false); }
  }}><div className="form-grid">
    <Field label="密钥名称"><input required maxLength={100} value={name} onChange={event => setName(event.target.value)} /></Field>
    <Field label="累计预算上限（美元）" hint="留空不限，0 表示禁止新请求；修改上限不会清零累计费用。"><input inputMode="decimal" value={budget} onChange={event => setBudget(event.target.value)} /></Field>
    <Field label="每日预算（美元）" hint="北京时间每日零点重置；留空不限，0 禁止新请求。"><input inputMode="decimal" value={daily} onChange={event => setDaily(event.target.value)} /></Field>
    <Field label="每月预算（美元）" hint="北京时间每月 1 日零点重置；留空不限。"><input inputMode="decimal" value={monthly} onChange={event => setMonthly(event.target.value)} /></Field>
    <Field label="最大并发请求" hint="0 不限；流式请求持续占用直到结束。"><input type="number" required min="0" max="1000" value={concurrent} onChange={event => setConcurrent(Number(event.target.value))} /></Field>
    <Field label="每分钟请求上限" hint="0 不限；滚动 60 秒窗口。"><input type="number" required min="0" max="10000" value={rpm} onChange={event => setRPM(Number(event.target.value))} /></Field>
    <Field label="有效期截至（北京时间）" hint="包含所选日期；留空表示不过期。"><input type="date" value={expiry} onChange={event => setExpiry(event.target.value)} /></Field>
    <label className="checkbox"><input type="checkbox" checked={enabled} onChange={event => setEnabled(event.target.checked)} />启用此密钥</label>
    <Field label="IP 与区域访问限制"><select value={ipMode} onChange={event => setIPMode(event.target.value as Key["ip_mode"])}><option value="">不限制</option><option value="allow">仅允许匹配的 IP 或区域</option><option value="deny">禁止匹配的 IP 或区域</option></select></Field>
    {ipMode && <><Field label="IP 地址或网段" hint="每行一条，例如 203.0.113.5、2001:db8::/32；可与区域一起填写。"><textarea value={ipRanges} onChange={event => setIPRanges(event.target.value)} rows={3} /></Field><KeyRegionPicker selected={ipRegions} change={setIPRegions} disabled={busy} /></>}
    <div className="full"><KeyModelPicker available={availableModels} selected={models} change={setModels} disabled={busy} /></div>
  </div><p className="field-hint">达到预算后阻止新请求，在途请求仍可产生费用；未知费用不计入，不能视为上游账单硬上限。周期用量自升级后开始记录，按请求开始日计入；限流窗口在服务重启后重置。</p>{error && <p className="form-error" role="alert">{error}</p>}<div className="form-footer"><button type="button" className="secondary" onClick={close}>取消</button><Button className="primary" busy={busy} type="submit">保存限制</Button></div></form></Dialog>;
}
