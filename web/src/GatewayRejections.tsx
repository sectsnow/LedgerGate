import { useEffect, useState } from "react";
import { ShieldAlert } from "lucide-react";
import { api } from "./api";
import { Badge, Pagination } from "./WorkspaceControls";
import CopyButton from "./CopyButton";

type Rejection = {
  at: string;
  request_id: string;
  key_name: string;
  client_ip: string;
  endpoint: string;
  status: number;
  reason: string;
};

export default function GatewayRejections({ query, revision }: { query: string; revision: number }) {
  const [rows, setRows] = useState<Rejection[]>([]);
  const [page, setPage] = useState(1);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  useEffect(() => setPage(1), [query, revision]);
  useEffect(() => {
    const controller = new AbortController();
    let pending = false;
    async function load() {
      if (pending) return;
      pending = true;
      try {
        const data = await api<Rejection[]>("/gateway-rejections", "GET", undefined, controller.signal);
        if (!controller.signal.aborted) { setRows(data); setError(""); }
      } catch (e) {
        if (!controller.signal.aborted) setError((e as Error).message);
      } finally {
        pending = false;
        if (!controller.signal.aborted) setLoading(false);
      }
    }
    void load();
    const timer = window.setInterval(() => { if (!document.hidden && page === 1 && !query) void load(); }, 5000);
    return () => { controller.abort(); window.clearInterval(timer); };
  }, [revision, page, query]);
  const filtered = rows.filter(row => [row.key_name, row.status, row.reason, row.endpoint, row.request_id, row.client_ip].join(" ").toLowerCase().includes(query.toLowerCase()));
  const size = 25;
  const current = Math.min(page, Math.ceil(filtered.length / size) || 1);
  return <section className="request-history-panel">
    <div className="panel-heading request-history-heading">
      <div><h2 className="icon-heading"><ShieldAlert size={18} aria-hidden="true" />网关拦截</h2><p>最近 200 条 · 仅本次运行 · 未转发，未计费</p></div>
      <span>共 {filtered.length} 条</span>
    </div>
    {error && <p className="form-error" role="alert">{error}</p>}
    {loading ? <p role="status">正在读取拦截记录…</p> : !filtered.length ? <div className="empty">暂无匹配的拦截记录</div> :
      <div className="rejection-list">{filtered.slice((current - 1) * size, current * size).map(row =>
        <article key={row.request_id}>
          <div className="rejection-head">
            <Badge status={row.status === 429 ? "limited" : "failed"}>{row.status}</Badge>
            <strong>{row.reason}</strong>
            <time dateTime={row.at}>{new Date(row.at).toLocaleString("zh-CN", { timeZone: "Asia/Shanghai", hour12: false })}</time>
          </div>
          <div className="rejection-meta">
            <span>密钥 {row.key_name || "未识别"}</span>
            <span>IP {row.client_ip || "未知"}</span>
            <code>{row.endpoint}</code>
            <div className="request-detail-id"><code>{row.request_id}</code><CopyButton text={row.request_id} label="复制拦截编号" /></div>
          </div>
        </article>
      )}</div>}
    {filtered.length > size && <div className="request-pagination"><Pagination page={current} pageSize={size} total={filtered.length} onPageChange={setPage} /></div>}
  </section>;
}
