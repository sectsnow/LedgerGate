import { useEffect, useState } from "react";
import { Download, Monitor } from "lucide-react";
import { api } from "./api";
import CopyButton from "./CopyButton";
import { ConfirmDialog } from "./WorkspaceControls";

const releaseURL = "https://github.com/sectsnow/LedgerGate/releases/latest/download";

export default function WidgetCredentialPanel() {
  const [configured, setConfigured] = useState<boolean | null>(null);
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [change, setChange] = useState<"regenerate" | "revoke" | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    api<{ configured: boolean }>("/widget/credential", "GET", undefined, controller.signal)
      .then(result => setConfigured(result.configured))
      .catch(error => { if (!controller.signal.aborted) setError((error as Error).message); });
    return () => controller.abort();
  }, []);

  async function update(revoke: boolean) {
    setBusy(true); setError("");
    try {
      if (revoke) {
        await api("/widget/credential", "DELETE");
        setConfigured(false); setToken("");
      } else {
        const result = await api<{ token: string }>("/widget/credential", "POST");
        setConfigured(true); setToken(result.token);
      }
    } finally { setBusy(false); }
  }
  const revoke = change === "revoke";

  return <section className="panel settings-panel">
    <div className="panel-heading"><div><h2 className="icon-heading"><Monitor size={18} aria-hidden="true" />桌面小部件</h2><p>生成只读凭证，供 Windows 小部件读取余额、用量和模型、渠道统计。</p></div></div>
    <div className="widget-settings">
      <p className="field-hint">{configured === null ? "正在读取凭证状态…" : configured ? "已启用只读凭证。重新生成或撤销后，原凭证立即失效。" : "尚未生成只读凭证。"}</p>
      {token && <div className="field"><label htmlFor="widget-credential">小部件凭证（仅显示一次）</label><div className="inline-actions"><input id="widget-credential" value={token} readOnly autoComplete="off" /><CopyButton text={token} label="复制小部件凭证" /></div><small>请复制到小部件设置中；关闭页面后无法再次查看。</small></div>}
      {error && <p className="form-error" role="alert">{error}</p>}
      <div className="inline-actions widget-actions">
        <button type="button" className="secondary" disabled={busy || configured === null} aria-haspopup={configured ? "dialog" : undefined} onClick={() => {
          if (configured) setChange("regenerate");
          else void update(false).catch(error => setError((error as Error).message));
        }}>{configured ? "重新生成凭证" : "生成凭证"}</button>
        {configured && <button type="button" className="secondary danger" disabled={busy} aria-haspopup="dialog" onClick={() => setChange("revoke")}>撤销凭证</button>}
        <a className="secondary widget-download" href={`${releaseURL}/LedgerGateWidget-Setup-x64.exe`} target="_blank" rel="noopener noreferrer"><Download size={14} aria-hidden="true" />下载 Windows 安装包</a>
        <a className="secondary widget-download" href={`${releaseURL}/LedgerGateWidget.exe`} target="_blank" rel="noopener noreferrer"><Download size={14} aria-hidden="true" />下载 Windows 便携版</a>
      </div>
      <p className="field-hint">便携版无需安装，需系统已安装 WebView2 Runtime；设置保存在当前 Windows 用户目录。</p>
    </div>
    {change && (
      <ConfirmDialog title={revoke ? "撤销小部件凭证" : "重新生成小部件凭证"} confirmLabel={revoke ? "撤销凭证" : "重新生成凭证"} close={() => setChange(null)} onConfirm={() => update(revoke)}>
        <p className="delete-description">{revoke ? "撤销后，已连接的桌面小部件将停止更新。" : "重新生成后，已连接的桌面小部件需要填写新凭证。"}</p>
      </ConfirmDialog>
    )}
  </section>;
}
