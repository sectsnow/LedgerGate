import { useEffect, useId, useState } from "react";
import { X } from "lucide-react";
import { api } from "./api";
import "./key-model-picker.css";

type RegionChoices = { countries: string[]; provinces: { code: string; name: string }[] };
const countryNames = new Intl.DisplayNames(["zh-Hans"], { type: "region" });

export default function KeyRegionPicker({ selected, change, disabled }: {
  selected: string[];
  change: (regions: string[]) => void;
  disabled: boolean;
}) {
  const id = useId();
  const [choices, setChoices] = useState<RegionChoices | null>(null);
  const [error, setError] = useState("");
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setError("");
    api<RegionChoices>("/keys/regions", "GET", undefined, controller.signal)
      .then(setChoices)
      .catch(error => { if (!controller.signal.aborted) setError(error.message); });
    return () => controller.abort();
  }, [retry]);
  const label = (code: string) => choices?.provinces.find(region => region.code === code)?.name
    || (code.length === 2 ? countryNames.of(code) : code) || code;
  const countries = choices?.countries.map(code => ({ code, name: label(code) }))
    .sort((a, b) => a.name.localeCompare(b.name, "zh-Hans")) || [];
  return <div className="field">
    <label htmlFor={id}>国家、地区或中国省份</label>
    <select id={id} value="" disabled={disabled || !choices} aria-describedby={`${id}-hint`} onChange={event => {
      const code = event.target.value;
      if (code && !selected.includes(code)) change([...selected, code]);
    }}>
      <option value="">{choices ? "选择区域（可多选）" : error ? "区域列表加载失败" : "正在加载区域…"}</option>
      <optgroup label="中国省份">
        {choices?.provinces.map(region => <option key={region.code} value={region.code} disabled={selected.includes(region.code)}>{region.name}</option>)}
      </optgroup>
      <optgroup label="国家或地区">
        {countries.map(region => <option key={region.code} value={region.code} disabled={selected.includes(region.code)}>{region.name}（{region.code}）</option>)}
      </optgroup>
    </select>
    {selected.length > 0 && <div className="key-model-options" aria-label="已选区域">
      {selected.map(code => <button type="button" className="key-model-option" key={code} disabled={disabled} aria-label={`移除${label(code)}`} onClick={() => change(selected.filter(region => region !== code))}>
        <span>{label(code)}</span><X size={13} aria-hidden="true" />
      </button>)}
      <button type="button" className="text-button" disabled={disabled} onClick={() => change([])}>清空选择</button>
    </div>}
    {error && <p className="form-error" role="alert">{error} <button type="button" className="text-button" disabled={disabled} onClick={() => setRetry(value => value + 1)}>重试</button></p>}
    <small id={`${id}-hint`}>可连续选择多个区域，点击已选项移除；与 IP 规则任一匹配即生效。区域判断需要本地 GeoIP 城市数据库，局域网请填写 IP 或网段。<a href="#settings/runtime">管理 GeoIP 数据库</a></small>
  </div>;
}
