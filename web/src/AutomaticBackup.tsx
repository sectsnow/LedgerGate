import { useEffect, useId, useState } from "react";
import { CalendarClock, Download, ShieldCheck } from "lucide-react";
import { api } from "./api";
import { backupPasswordError } from "./backupPasswordError";

const path = "/backup/automatic";
const time = (value: string) => new Date(value).toLocaleString("zh-CN", { timeZone: "Asia/Shanghai", hour12: false });
type Schedule = { enabled: boolean; clock: string; keep: number };
type BackupStatus = {
  schedule: Schedule;
  has_password: boolean;
  task: { started_at: string | null; finished_at: string | null; last_success_at: string | null; error: string; summary: string };
  files: { name: string; created_at: string; bytes: number }[];
};

export default function AutomaticBackup() {
  const id = useId();
  const [status, setStatus] = useState<BackupStatus | null>(null);
  const [form, setForm] = useState<Schedule | null>(null);
  const [password, setPassword] = useState("");
  const [clearPassword, setClearPassword] = useState(false);
  const [busy, setBusy] = useState(false);
  const [revision, setRevision] = useState(0);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const [readError, setReadError] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    let pending = false;
    async function load() {
      if (pending) return;
      pending = true;
      try {
        const next = await api<BackupStatus>(path, "GET", undefined, controller.signal);
        if (!controller.signal.aborted) { setStatus(next); setReadError(""); }
      } catch (error) {
        if (!controller.signal.aborted) setReadError((error as Error).message);
      } finally { pending = false; }
    }
    void load();
    const timer = window.setInterval(() => { if (!document.hidden) void load(); }, 15000);
    return () => { controller.abort(); window.clearInterval(timer); };
  }, [revision]);

  const value = form ?? status?.schedule;
  async function save(run: boolean) {
    if (!value) return;
    if (!run && password) {
      const message = backupPasswordError(password);
      if (message) { setError(message); return; }
    }
    setBusy(true); setError(""); setMessage("");
    try {
      if (run) {
        await api(path, "POST");
      } else {
        await api(path, "PUT", { ...value, password, clear_password: clearPassword });
        setForm(null); setPassword(""); setClearPassword(false);
        setStatus(previous => previous && { ...previous, schedule: value, has_password: !clearPassword && (!!password || previous.has_password) });
      }
      setMessage(run ? "自动备份已生成" : "自动备份设置已保存");
    } catch (error) { setError((error as Error).message); }
    finally { setBusy(false); setRevision(value => value + 1); }
  }

  async function verify(file: BackupStatus["files"][number]) {
    setBusy(true); setMessage(""); setError("");
    try {
      const result = await api<{ verified: boolean }>(`${path}/${encodeURIComponent(file.name)}/verify`, "POST");
      if (!result.verified) throw new Error("未收到校验结果");
      setMessage(`${time(file.created_at)} 备份解密、完整性和当前版本打开检查通过`);
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }

  return <details className="backup-help">
    <summary><span className="icon-label"><CalendarClock size={15} aria-hidden="true" />自动备份</span></summary>
    {readError && <p className="form-error" role="alert">{readError}</p>}
    {value && status ? <>
      <p className="field-hint">备份保存在服务器数据目录，使用设置的备份密码加密。请保存密码，并下载需要异地保留的副本。</p>
      <form className="backup-restore" onSubmit={event => { event.preventDefault(); void save(false); }}>
        <label className="checkbox"><input disabled={busy} type="checkbox" checked={value.enabled} onChange={event => { setForm({ ...value, enabled: event.target.checked }); setClearPassword(false); }} />启用每日自动备份</label>
        <div className="form-grid">
          <label className="field">执行时间（北京时间）<input disabled={busy} type="time" required value={value.clock} onChange={event => setForm({ ...value, clock: event.target.value })} /></label>
          <label className="field">保留份数<input disabled={busy} type="number" min={1} max={90} required value={value.keep || ""} onChange={event => setForm({ ...value, keep: Number(event.target.value) })} /></label>
          <div className="field"><label htmlFor={id}>自动备份密码</label><input id={id} disabled={busy || clearPassword} type="password" autoComplete="new-password" maxLength={256} value={password} onChange={event => setPassword(event.target.value)} /><small>{status.has_password ? "已保存密码，留空沿用。更改后旧备份仍使用旧密码。" : "请输入 12–256 字节的密码。"}</small></div>
        </div>
        {status.has_password && !value.enabled && <label className="checkbox"><input type="checkbox" disabled={busy} checked={clearPassword} onChange={event => { setClearPassword(event.target.checked); setPassword(""); }} />清除保存的备份密码</label>}
        <div className="inline-actions"><button className="primary" disabled={busy} type="submit">保存自动备份</button><button className="secondary" type="button" disabled={busy || !status.has_password} onClick={() => void save(true)}>立即备份</button></div>
      </form>
      <p className="field-hint">最近成功 {status.task.last_success_at ? time(status.task.last_success_at) : "暂无"}{status.task.summary && ` · ${status.task.summary}`}</p>
      {status.task.error && <p className="form-error" role="alert">{status.task.error}</p>}
      {status.files.length > 0 && <ul className="automatic-backup-files">
        {status.files.map(file => <li key={file.name}>
          <div><time dateTime={file.created_at}>{time(file.created_at)}</time><small>{(file.bytes / 1024 ** 2).toFixed(2)} MiB</small></div>
          <div className="inline-actions">
            <button type="button" disabled={busy || !status.has_password} className="text-button icon-label" onClick={() => void verify(file)}><ShieldCheck size={14} aria-hidden="true" />校验</button>
            <a className="text-button icon-label" href={`/api${path}/${encodeURIComponent(file.name)}`} download={file.name}><Download size={14} aria-hidden="true" />下载</a>
          </div>
        </li>)}
      </ul>}
    </> : !readError && <p role="status">正在读取自动备份计划…</p>}
    {error && <p className="form-error" role="alert">{error}</p>}
    {message && <p className="field-hint" role="status">{message}</p>}
  </details>;
}
