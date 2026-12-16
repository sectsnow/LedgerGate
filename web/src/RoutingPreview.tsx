import { useEffect, useRef, useState } from "react";
import { Route, Play } from "lucide-react";
import { api, protocolNames, type Group, type Key } from "./api";
import { Badge, Dialog, Field } from "./WorkspaceControls";

type Result = {
  reason: string;
  client_ip: string;
  selected: number;
  members: { route_id: number; channel: string; model: string; protocol: string; reason: string }[];
};

export default function RoutingPreview({ group, disabled }: { group: Group; disabled: boolean }) {
  const [open, setOpen] = useState(false);
  return <>
    <button type="button" className="secondary" disabled={disabled} onClick={() => setOpen(true)}><Route size={14} />模拟选路</button>
    {open && <Dialog title={`模拟选路 · ${group.name}`} close={() => setOpen(false)}>
      <PreviewForm group={group} />
    </Dialog>}
  </>;
}

function PreviewForm({ group }: { group: Group }) {
  const [keys, setKeys] = useState<Key[]>([]);
  const [key, setKey] = useState("");
  const [protocol, setProtocol] = useState("responses");
  const [clientIP, setClientIP] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<Result | null>(null);
  const [error, setError] = useState("");
  const controller = useRef<AbortController | null>(null);
  useEffect(() => {
    const request = new AbortController();
    controller.current = request;
    void api<Key[]>("/keys", "GET", undefined, request.signal).then(setKeys)
      .catch(e => { if (!request.signal.aborted) setError(e.message); });
    return () => request.abort();
  }, []);

  async function preview() {
    const signal = controller.current?.signal;
    setBusy(true); setError(""); setResult(null);
    try {
      const next = await api<Result>("/groups/preview", "POST", {
        group_id: group.id, protocol, key_id: Number(key), client_ip: clientIP.trim(),
      }, signal);
      if (!signal?.aborted) setResult(next);
    } catch (e) {
      if (!signal?.aborted) setError((e as Error).message);
    } finally { if (!signal?.aborted) setBusy(false); }
  }

  return <form className="request-detail" onSubmit={event => { event.preventDefault(); void preview(); }} onChange={() => { setResult(null); setError(""); }}>
    <div className="form-grid">
      <Field label="客户端协议"><select value={protocol} disabled={busy} onChange={e => setProtocol(e.target.value)}>
        {Object.entries(protocolNames).map(([id, name]) => <option key={id} value={id}>{name}</option>)}
      </select></Field>
      <Field label="网关密钥"><select value={key} disabled={busy} onChange={e => setKey(e.target.value)}>
        <option value="">仅检查路由</option>
        {keys.map(item => <option key={item.id} value={item.id}>{item.name} · {item.prefix}</option>)}
      </select></Field>
      {key && <Field label="模拟来源 IP"><input value={clientIP} disabled={busy} placeholder="默认使用当前访问 IP" onChange={e => setClientIP(e.target.value)} /></Field>}
    </div>
    <div className="inline-actions"><button type="submit" className="primary" disabled={busy}><Play size={14} />{busy ? "计算中…" : "开始模拟"}</button>
      <span className="field-hint">新会话 · 基础文本 · 不调用上游</span></div>
    {error && <p className="form-error" role="alert">{error}</p>}
    {result && <section className="request-attempts">
      <h3 role="status">{result.selected ? "预计命中 " + result.members.find(m => m.route_id === result.selected)?.channel : result.reason}</h3>
      {key && <p className="field-hint">来源 IP {result.client_ip || "未知"}</p>}
      <ol>{result.members.map(m => <li key={m.route_id}>
        <div><strong>{m.channel}</strong><code className="model-identifier">{m.model}</code>
          {m.route_id === result.selected && <Badge status="ok">预计命中</Badge>}</div>
        <p className="field-hint">{m.protocol && (m.protocol === protocol ? "同协议" : "转换至 " + protocolNames[m.protocol]) + " · "}{m.reason}</p>
      </li>)}</ol>
    </section>}
  </form>;
}
