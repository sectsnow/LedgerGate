import { badgeMetrics, metricLabels, type DisplayPrefs } from "./widgetDisplay.ts";

export default function WidgetDisplaySettings({ prefs, currencies, open, onOpen, onChange, onReset }: {
  prefs: DisplayPrefs; currencies: string[]; open: boolean; onOpen: (value: boolean) => void;
  onChange: (value: Partial<DisplayPrefs>) => void; onReset: () => Promise<void>;
}) {
  return <details className="display-settings" open={open} onToggle={event => onOpen(event.currentTarget.open)}>
    <summary>浮标与贴边</summary>
    <div className="display-settings-fields">
      <label className="preference-row"><span>拖到左右边缘后自动收起</span><input type="checkbox" checked={prefs.autoHide} onChange={event => onChange({ autoHide: event.target.checked })} /></label>
      <label className="preference-row"><span>保持贴边面板展开</span><input type="checkbox" checked={prefs.keepExpanded} onChange={event => onChange({ keepExpanded: event.target.checked })} /></label>
      <label className="preference-row"><span>浮标避让当前屏幕的全屏应用</span><input type="checkbox" checked={prefs.avoidFullscreen} onChange={event => onChange({ avoidFullscreen: event.target.checked })} /></label>
      <label className="preference-row"><span>默认浮标数据</span><select value={prefs.metric} onChange={event => onChange({ metric: event.target.value as DisplayPrefs["metric"] })}>{badgeMetrics.map(metric => <option key={metric} value={metric}>{metricLabels[metric]}</option>)}</select></label>
      <label className="preference-row"><span>金额币种</span><select value={prefs.currency} onChange={event => onChange({ currency: event.target.value })}><option value="">自动选择</option>{[...new Set([...currencies, ...(prefs.currency ? [prefs.currency] : [])])].map(currency => <option key={currency} value={currency}>{currency || "未设置单位"}</option>)}</select></label>
      <label className="preference-row"><span>每 8 秒切换浮标数据</span><input type="checkbox" checked={prefs.rotate} onChange={event => onChange({ rotate: event.target.checked })} /></label>
      <fieldset className="rotation-metrics"><legend>轮播内容</legend>{badgeMetrics.map(metric => <label key={metric}><input type="checkbox" checked={prefs.metrics.includes(metric)} disabled={prefs.metrics.length === 1 && prefs.metrics.includes(metric)} onChange={event => onChange({ metrics: event.target.checked ? [...prefs.metrics, metric] : prefs.metrics.filter(value => value !== metric) })} /><span>{metricLabels[metric]}</span></label>)}</fieldset>
      <p className="preference-note">仅显示今日数据；多币种分别展示，自动选择适用于单币种。单击展开，右键切换指标或隐藏到托盘。</p>
      <div className="preference-row"><span>窗口位置</span><button type="button" className="secondary" aria-label="重置窗口位置" onClick={() => void onReset()}>重置</button></div>
    </div>
  </details>;
}
