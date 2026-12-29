import { useEffect, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import WidgetDisplaySettings from "./WidgetDisplaySettings";
import type { DisplayPrefs } from "./widgetDisplay";
import type { ReadingPrefs } from "./reading";

type Update = { version: string; available: boolean };
export default function WidgetSettings({ version, reading, onReading, prefs, currencies, onPrefs, onReset, onConnection, onClose }: {
  version: string; reading: ReadingPrefs; onReading: (value: ReadingPrefs) => void; prefs: DisplayPrefs; currencies: string[];
  onPrefs: (value: Partial<DisplayPrefs>) => void; onReset: () => Promise<void>; onConnection: () => void; onClose: () => void;
}) {
  const [autostart, setAutostart] = useState<boolean | null>(null);
  const [startupBusy, setStartupBusy] = useState(false);
  const [startupError, setStartupError] = useState("");
  const [checking, setChecking] = useState(false);
  const [update, setUpdate] = useState<Update | null>(null);
  const [updateError, setUpdateError] = useState("");
  const [displayOpen, setDisplayOpen] = useState(false);
  useEffect(() => {
    let active = true;
    void invoke<boolean>("get_autostart").then(value => { if (active) setAutostart(value); }).catch(reason => { if (active) setStartupError(String(reason)); });
    const escape = (event: KeyboardEvent) => { if (event.key === "Escape" && !event.defaultPrevented) onClose(); };
    window.addEventListener("keydown", escape);
    return () => { active = false; window.removeEventListener("keydown", escape); };
  }, [onClose]);
  async function changeStartup(enabled: boolean) {
    setStartupBusy(true); setStartupError("");
    try { setAutostart(await invoke<boolean>("set_autostart", { enabled })); }
    catch (reason) { setStartupError(String(reason)); }
    finally { setStartupBusy(false); }
  }
  async function checkUpdate() {
    setChecking(true); setUpdateError(""); setUpdate(null);
    try { setUpdate(await invoke<Update>("check_widget_update")); }
    catch (reason) { setUpdateError(String(reason)); }
    finally { setChecking(false); }
  }
  function openRelease(asset: string | null = null) {
    if (update) void invoke("open_widget_release", { version: update.version, asset }).catch(reason => setUpdateError(String(reason)));
  }
  return <div className="widget-preferences" aria-label="小部件设置">
    <div className="section-title"><h2>小部件设置</h2><button type="button" className="secondary" onClick={onClose}>完成</button></div>
    <section className="preference-section" aria-labelledby="reading-settings-title">
      <h3 id="reading-settings-title">阅读方式</h3>
      <div className="preference-group">
        <label className="preference-row"><span>优先显示人民币估算</span><input type="checkbox" checked={prefs.preferCNY} onChange={event => onPrefs({ preferCNY: event.target.checked })} /></label>
        <p className="preference-note">影响面板和浮标。未折算时显示原金额，部分折算时仅合计已知金额。</p>
        <label className="preference-row"><span>内容密度</span><select value={reading.density} onChange={event => onReading({ ...reading, density: event.target.value as ReadingPrefs["density"] })}><option value="comfortable">舒适</option><option value="compact">紧凑</option></select></label>
        <label className="preference-row"><span>文字大小</span><select value={reading.textSize} onChange={event => onReading({ ...reading, textSize: event.target.value as ReadingPrefs["textSize"] })}><option value="standard">标准</option><option value="large">大字</option></select></label>
        <div className="preference-row"><span>总览分区</span><button type="button" className="secondary" aria-label="展开总览全部分区" onClick={() => onReading({ ...reading, collapsed: [] })}>全部展开</button></div>
      </div>
      <p className="preference-note">分区可分别折叠，自动记住状态。金额保留两位小数，悬停查看完整精度。</p>
    </section>
    <WidgetDisplaySettings prefs={prefs} currencies={currencies} open={displayOpen} onOpen={setDisplayOpen} onChange={onPrefs} onReset={onReset} />
    <section className="preference-section" aria-labelledby="startup-settings-title">
      <h3 id="startup-settings-title">启动与更新</h3>
      <div className="preference-group">
        <label className="preference-row"><span>登录 Windows 后自动启动{startupBusy ? "（保存中）" : ""}</span><input type="checkbox" checked={autostart === true} disabled={autostart === null || startupBusy} onChange={event => void changeStartup(event.target.checked)} /></label>
        <div className="preference-row"><div className="preference-version"><span>当前版本</span><small>{version ? `v${version}` : "读取中"}</small></div><button type="button" className="secondary" disabled={checking || !version} onClick={() => void checkUpdate()}>{checking ? "正在检查…" : "检查更新"}</button></div>
      </div>
      {startupError && <p className="error" role="alert">{startupError}</p>}
      <p className="preference-note">移动便携版后需重新开启启动项。仅手动检查正式版本，不自动安装，也不上传连接信息或凭证。</p>
      <div role="status" className="update-status">{update && <p>{update.available ? `发现新版本 v${update.version}` : `未发现更新（远端 v${update.version}）`}</p>}</div>
      {update?.available && <div className="update-actions"><button type="button" className="secondary" onClick={() => openRelease()}>查看更新说明</button><button type="button" className="secondary" onClick={() => openRelease("installer")}>下载安装包</button><button type="button" className="secondary" onClick={() => openRelease("portable")}>下载便携版</button></div>}
      {updateError && <p className="error" role="alert">{updateError}</p>}
    </section>
    <div className="preferences-footer"><button type="button" className="secondary" onClick={onConnection}>连接设置</button></div>
  </div>;
}
