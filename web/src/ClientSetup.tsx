import { useState } from "react";
import { api, channelEnabled, type ChannelRow, type Group, type Key } from "./api";
import CopyButton from "./CopyButton";
import { Field } from "./WorkspaceControls";
import { clientAddress, clientConfig, clients, type Client } from "./clientSetup";

export default function ClientSetup({ keys, groups, channels }: { keys: Key[]; groups: Group[]; channels: ChannelRow[] }) {
  const [client, setClient] = useState<Client>("Codex");
  const [address, setAddress] = useState(location.origin);
  const [keyID, setKeyID] = useState(0);
  const [model, setModel] = useState("");
  const activeKeys = keys.filter(key => key.enabled && (!key.expires_at || Date.parse(key.expires_at) > Date.now()));
  const key = activeKeys.find(key => key.id === keyID) ?? activeKeys[0];
  const models = groups.filter(group => {
    if (key?.allowed_models?.length && !key.allowed_models.includes(group.name)) return false;
    return group.routes.some(route => {
      if (group.strategy === "manual" && group.active_route_id !== route.id) return false;
      const channel = channels.find(row => row.channel.id === route.channel_id);
      if (!channelEnabled(channel)) return false;
      const protocols = channel?.channel.protocols?.length ? channel.channel.protocols : [channel?.channel.protocol];
      return client === "Gemini" ? protocols.includes("gemini") : protocols.some(protocol => protocol && protocol !== "gemini");
    });
  });
  const selected = models.some(row => row.name === model) ? model : models[0]?.name ?? "";
  const base = clientAddress(address);
  const snippet = clientConfig(client, address, selected);
  return <section className="panel gateway-key-panel" id="client-setup" tabIndex={-1}>
    <div className="panel-heading"><div><h2>客户端接入</h2><p>选择客户端、网关密钥和模型后复制配置。先在终端设置 LEDGERGATE_API_KEY。</p></div></div>
    <div className="client-setup-body">
    <div className="form-grid">
      <Field label="客户端"><select value={client} onChange={event => setClient(event.target.value as Client)}>{clients.map(name => <option key={name}>{name}</option>)}</select></Field>
      <Field label="客户端可访问的网关地址"><input type="url" value={address} onChange={event => setAddress(event.target.value)} /></Field>
      <Field label="网关密钥"><select value={key?.id ?? ""} disabled={!activeKeys.length} onChange={event => setKeyID(Number(event.target.value))}>{!activeKeys.length && <option value="">暂无可用密钥</option>}{activeKeys.map(row => <option key={row.id} value={row.id}>{row.name} · {row.prefix}</option>)}</select></Field>
      <Field label="统一模型"><select value={selected} disabled={!models.length} onChange={event => setModel(event.target.value)}>{!models.length && <option value="">暂无可用模型</option>}{models.map(group => <option key={group.id}>{group.name}</option>)}</select></Field>
    </div>
    {!base && <p className="form-error" role="alert">请输入完整的 HTTP 或 HTTPS 网关地址。</p>}
    {client === "Codex" && <p className="field-hint">将配置合并到 Codex 的 config.toml。跨渠道续接需要原生 Responses。续接时请保持同一把网关密钥和统一模型，原渠道不可用时需等待恢复或新建会话。</p>}
    {client === "Claude Code" && <p className="field-hint">在启动 Claude Code 的终端使用以下配置。优先选用支持 Anthropic Messages 的上游。</p>}
    {snippet && <textarea className="code-block" aria-label={`${client} 接入示例`} readOnly value={snippet} rows={client === "Codex" ? 8 : 4} />}
    <div className="inline-actions">
      <CopyButton label="复制接入示例" disabled={!snippet} text={snippet} />
      <CopyButton label="复制所选密钥" disabled={!key?.can_copy} text={async () => (await api<{ token: string }>(`/keys/${key!.id}/copy`, "POST")).token} />
    </div>
    </div>
  </section>;
}
