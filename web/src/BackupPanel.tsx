import { useId, useState, type ComponentType, type ReactNode } from "react";
import { Archive, ArchiveRestore, Download, LoaderCircle, ShieldCheck, Upload } from "lucide-react";
import { backupPasswordError } from "./backupPasswordError";
import AutomaticBackup from "./AutomaticBackup";
import "./data-transfer.css";

type DialogComponent = ComponentType<{ title: string; children: ReactNode; close: () => void }>;

export default function BackupPanel({ dialog: Dialog }: { dialog: DialogComponent }) {
  const id = useId();
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const [restorePassword, setRestorePassword] = useState("");
  const [restoreError, setRestoreError] = useState("");
  const [verifying, setVerifying] = useState(false);
  const [verified, setVerified] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [restoring, setRestoring] = useState(false);
  function chooseFile(next: File | null) {
    setRestoreError(""); setVerified(false); setFile(null);
    if (next && (!next.name.toLowerCase().endsWith(".lgb") || next.size > 4 * 1024 ** 3 + 1024 ** 2)) {
      setRestoreError("请选择不超过 4 GiB 的 .lgb 备份文件。"); return;
    }
    setFile(next);
  }
  async function restore(verifyOnly = false) {
    if (!file) return;
    const invalid = backupPasswordError(restorePassword);
    if (invalid) { setRestoreError(invalid); return; }
    setRestoring(true); setVerifying(verifyOnly); setRestoreError(""); setVerified(false);
    try {
      const body = new FormData(); body.append("file", file); body.append("password", restorePassword);
      if (!verifyOnly) body.append("confirm", "恢复");
      const response = await fetch(verifyOnly ? "/api/backup/verify" : "/api/backup/restore", { method: "POST", credentials: "same-origin", headers: { "X-LedgerGate-Request": "1" }, body });
      const result = await response.json().catch(() => ({}));
      if (response.status === 401) { window.dispatchEvent(new Event("session-expired")); return; }
      if (!response.ok) throw new Error(result.error?.message || (verifyOnly ? "校验失败" : "恢复失败"));
      if (verifyOnly) {
        if (result.verified !== true) throw new Error("未收到校验结果");
        setVerified(true); return;
      }
      setRestorePassword("");
      window.dispatchEvent(new CustomEvent("session-expired", { detail: result.environment_managed ? "备份已恢复，请使用部署配置指定的管理员密码登录。" : "备份已恢复，请使用备份中的管理员密码登录。" }));
    } catch (error) { setRestoreError((error as Error).message); }
    finally { setRestoring(false); setVerifying(false); setConfirming(false); }
  }
  return <section className="panel backup-panel"><div className="panel-heading"><div><h2 className="icon-heading"><Archive size={18} aria-hidden="true" />备份与恢复</h2><p>下载加密备份，包含配置、用量统计、解密主密钥与管理员密码。内存中的近期请求及正文不随备份保存。</p></div></div>
    <form className="backup-controls" onSubmit={async event => {
      event.preventDefault();
      const invalid = backupPasswordError(password);
      if (invalid) { setError(invalid); return; }
      setBusy(true); setError("");
      try {
        const response = await fetch("/api/backup", { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json", "X-LedgerGate-Request": "1" }, body: JSON.stringify({ password }) });
        if (response.status === 401) window.dispatchEvent(new Event("session-expired"));
        if (!response.ok) { const result = await response.json().catch(() => ({})); throw new Error(result.error?.message || "备份失败"); }
        const blob = await response.blob();
        const url = URL.createObjectURL(blob), link = document.createElement("a");
        link.href = url; link.download = response.headers.get("Content-Disposition")?.match(/filename="([^"]+)"/)?.[1] || "ledgergate.lgb";
        document.body.appendChild(link); link.click(); link.remove(); setTimeout(() => URL.revokeObjectURL(url), 1000); setPassword("");
      } catch (error) { setError((error as Error).message); }
      finally { setBusy(false); }
    }}>
      <div className="field"><label htmlFor={id}>备份密码</label><input id={id} type="password" autoComplete="new-password" required maxLength={256} disabled={busy || restoring} value={password} onChange={event => setPassword(event.target.value)} /><small>12–256 字节。恢复时需要此密码，请自行保存。</small></div>
      <button className="secondary" disabled={busy || restoring}>{busy ? <LoaderCircle size={15} className="spin" aria-hidden="true" /> : <Download size={15} aria-hidden="true" />}{busy ? "正在创建…" : "下载加密备份"}</button>
      {error && <p className="form-error" role="alert">{error}</p>}
    </form>
    <AutomaticBackup />
    <details className="backup-help"><summary><span className="icon-label"><ArchiveRestore size={15} aria-hidden="true" />恢复备份</span></summary>
      <form className="backup-restore" onSubmit={event => {
        event.preventDefault(); setRestoreError("");
        const invalid = backupPasswordError(restorePassword);
        if (invalid) { setRestoreError(invalid); return; }
        setConfirming(true);
      }}>
        <p>选择或拖入不超过 4 GiB 的 .lgb 完整备份，输入创建备份时的密码。“仅校验”会试开临时副本，当前数据和登录状态保持不变。确认恢复后才会替换数据，并保留原数据副本，恢复成功后需要重新登录。旧版备份中的请求明细会先归档，再转换为用量统计。</p>
        <div className="transfer-dropzone" onDragOver={event => event.preventDefault()} onDrop={event => { event.preventDefault(); if (!busy && !restoring) chooseFile(event.dataTransfer.files[0] || null); }}>
          <label htmlFor={`${id}-file`}>选择或拖入 .lgb 备份文件</label><input id={`${id}-file`} type="file" accept=".lgb" disabled={busy || restoring} onChange={event => chooseFile(event.target.files?.[0] || null)} />
          {file && <p>{file.name} · {(file.size / 1024 / 1024).toFixed(2)} MiB</p>}
        </div>
        <div className="field"><label htmlFor={`${id}-restore-password`}>该备份的加密密码</label><input id={`${id}-restore-password`} type="password" autoComplete="off" required maxLength={256} disabled={busy || restoring} value={restorePassword} onChange={event => { setRestorePassword(event.target.value); setVerified(false); setRestoreError(""); }} /></div>
        <div className="inline-actions">
          <button className="secondary" type="button" disabled={busy || restoring || !file} onClick={() => void restore(true)}>
            {verifying ? <LoaderCircle size={15} className="spin" aria-hidden="true" /> : <ShieldCheck size={15} aria-hidden="true" />}{verifying ? "正在校验…" : "仅校验"}
          </button>
          <button className="secondary" type="submit" disabled={busy || restoring || !file}><Upload size={15} aria-hidden="true" />上传并恢复</button>
        </div>
        {verified && <p className="field-hint" role="status">备份解密、数据库完整性和当前版本打开检查通过，运行数据未更改。</p>}
        {restoreError && <p className="form-error" role="alert">{restoreError}</p>}
      </form>
    </details>
    {confirming && <Dialog title="确认恢复完整备份" close={() => { if (!restoring) setConfirming(false); }}>
      <p>将使用“{file?.name}”替换当前全部账户、渠道、模型、密钥、设置和用量统计，并清空内存中的近期请求。恢复前的原数据会自动保留。</p>
      <p className="field-hint">上传和校验期间仍可转发请求。切换数据时会暂停接收新请求并等待在途操作完成。恢复后请重新登录，并检查自动备份设置。</p>
      <div className="form-footer"><button className="secondary" type="button" disabled={restoring} onClick={() => setConfirming(false)}>取消</button><button className="destructive" type="button" disabled={restoring} onClick={() => void restore()}>{restoring ? "正在校验并恢复…" : "确认替换并恢复"}</button></div>
    </Dialog>}
  </section>;
}
