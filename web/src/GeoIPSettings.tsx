import { useEffect, useId, useState } from "react";
import { Download, Globe, LoaderCircle, Save } from "lucide-react";
import { api, type Settings } from "./api";

type GeoIPStatus = {
  available: boolean;
  updating: boolean;
  path: string;
  source: string;
  build_at: string | null;
  update_days: number;
  update_time: string;
  next_update_at: string | null;
  task: Settings["sync_tasks"][number];
};
const date = (value: string | null) => value ? new Date(value).toLocaleString("zh-CN", { timeZone: "Asia/Shanghai", hour12: false }) : "尚未记录";

export default function GeoIPSettings() {
  const id = useId();
  const [status, setStatus] = useState<GeoIPStatus | null>(null);
  const [draft, setDraft] = useState<{ update_days: number; update_time: string } | null>(null);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    let pending = false;
    async function load() {
      if (pending) return;
      pending = true;
      try {
        const next = await api<GeoIPStatus>("/geoip", "GET", undefined, controller.signal);
        setStatus(next);
        setDraft(previous => previous || { update_days: next.update_days, update_time: next.update_time });
      } catch (error) { if (!controller.signal.aborted) setError((error as Error).message); }
      finally { pending = false; }
    }
    void load();
    const timer = setInterval(() => { if (!document.hidden) void load(); }, 5000);
    return () => { controller.abort(); clearInterval(timer); };
  }, []);
  async function submit(update: boolean) {
    setBusy(update ? "update" : "save"); setError(""); setMessage("");
    try {
      const next = update
        ? await api<GeoIPStatus>("/geoip/update", "POST", {})
        : await api<GeoIPStatus>("/geoip", "PUT", draft);
      setStatus(next);
      setMessage(update ? next.task.summary || "数据库更新完成" : "GeoIP 更新计划已保存。");
    } catch (error) {
      setError((error as Error).message);
      try { setStatus(await api<GeoIPStatus>("/geoip")); } catch { /* 保留原错误信息。 */ }
    } finally { setBusy(""); }
  }
  return <form className="panel settings-panel" onSubmit={event => { event.preventDefault(); void submit(false); }}>
    <div className="panel-heading"><div><h2 className="icon-heading"><Globe size={18} aria-hidden="true" />GeoIP 城市数据库</h2><p>下载公开镜像中的 GeoLite2 City，支持国家和省份访问限制，无需账号或下载密钥。</p></div></div>
    <div className="settings-fields">
      {status && <>
        <p role="status">{status.updating || busy === "update" ? "正在下载并校验数据库…" : status.available ? "数据库已就绪" : "尚未安装可用的城市数据库"}</p>
        <dl className="build-info-grid">
          <div><dt>数据库日期</dt><dd>{status.build_at ? new Date(status.build_at).toLocaleDateString("zh-CN", { timeZone: "UTC" }) : "尚未安装"}</dd></div>
          <div><dt>上次成功检查</dt><dd>{date(status.task.last_success_at)}</dd></div>
          <div><dt>下次自动更新（北京时间）</dt><dd>{status.next_update_at ? date(status.next_update_at) : "已关闭"}</dd></div>
        </dl>
        <p className="field-hint">数据库位置：<code>{status.path}</code><br />来源：<a href="https://github.com/P3TERX/GeoLite.mmdb" target="_blank" rel="noreferrer">P3TERX / GeoLite.mmdb 公开镜像</a>；启用全局代理后，数据库下载也使用该代理。</p>
        {status.task.error && <p className="form-error" role="alert">上次更新失败：{status.task.error}</p>}
      </>}
      {draft && <div className="form-grid">
        <div className="field"><label htmlFor={`${id}-days`}>自动更新间隔（天）</label><input id={`${id}-days`} type="number" required min={0} max={90} disabled={!!busy} value={draft.update_days} onChange={event => setDraft({ ...draft, update_days: Number(event.target.value) })} /><small>默认 7 天；0 表示关闭自动更新，仍可手动更新。</small></div>
        <div className="field"><label htmlFor={`${id}-time`}>更新时间（北京时间）</label><input id={`${id}-time`} type="time" required disabled={!!busy} value={draft.update_time} onChange={event => setDraft({ ...draft, update_time: event.target.value })} /><small>保存后生效；服务每分钟检查一次到期任务。</small></div>
      </div>}
      <p className="field-hint">首次缺库时自动下载；下载和校验成功后替换，更新期间继续使用旧库，无需重启。手动更新会重新计算下一次更新日期；失败后在次日设定时刻重试。关闭自动更新后停止定时任务。</p>
      {status?.task.summary && !status.updating && <p className="field-hint">上次结果：{status.task.summary}</p>}
      {error && <p className="form-error" role="alert">{error}</p>}
      {message && <p role="status">{message}</p>}
      {!status && !error && <p role="status">正在读取数据库状态…</p>}
    </div>
    <div className="form-footer">
      <button type="button" className="secondary" disabled={!!busy || !status || status.updating} onClick={() => void submit(true)}>{busy === "update" || status?.updating ? <LoaderCircle size={15} className="spin" aria-hidden="true" /> : <Download size={15} aria-hidden="true" />}{busy === "update" || status?.updating ? "正在更新…" : "立即更新数据库"}</button>
      <button className="primary" type="submit" disabled={!!busy || !draft}>{busy === "save" ? <LoaderCircle size={15} className="spin" aria-hidden="true" /> : <Save size={15} aria-hidden="true" />}保存更新计划</button>
    </div>
  </form>;
}
