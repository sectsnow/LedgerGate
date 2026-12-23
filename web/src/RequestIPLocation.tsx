import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { MapPin, Network } from "lucide-react";
import { api } from "./api";

type IPPlace = { ip: string; location: string };
type IPLookup = {
  locations: Record<string, string>;
  loading: string[];
  error: string;
  lookup: (ips: string[]) => Promise<void>;
};
const IPLookupContext = createContext<IPLookup | null>(null);

export function RequestIPLocations({ children }: { children: ReactNode }) {
  const [locations, setLocations] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState<string[]>([]);
  const [error, setError] = useState("");
  const controller = useRef<AbortController | null>(null);
  useEffect(() => () => controller.current?.abort(), []);
  async function lookup(ips: string[]) {
    if (controller.current) return;
    const pending = [...new Set(ips.filter(ip => ip && !locations[ip]))];
    if (!pending.length) return;
    const request = new AbortController();
    controller.current = request;
    setLoading(pending); setError("");
    try {
      for (let start = 0; start < pending.length; start += 200) {
        const result = await api<{ items: IPPlace[] }>("/requests/ip-locations", "POST", { ips: pending.slice(start, start + 200) }, request.signal);
        if (request.signal.aborted) return;
        setLocations(previous => ({ ...previous, ...Object.fromEntries(result.items.map(item => [item.ip, item.location])) }));
      }
    } catch (error) {
      if (!request.signal.aborted) setError((error as Error).message);
    } finally {
      if (!request.signal.aborted) setLoading([]);
      controller.current = null;
    }
  }
  return <IPLookupContext.Provider value={{ locations, loading, error, lookup }}>{children}</IPLookupContext.Provider>;
}

export function RequestIPLookupToolbar({ ips }: { ips: string[] }) {
  const lookup = useContext(IPLookupContext)!;
  const pending = [...new Set(ips.filter(ip => ip && !lookup.locations[ip]))];
  return (
    <div className="request-ip-toolbar">
      <span role="status">{lookup.loading.length ? `正在获取 ${lookup.loading.length} 个 IP 的地区…` : `${pending.length} 个 IP 待获取地区`}</span>
      <button className="secondary" type="button" title="查询当前列表中尚未获取地区的 IP，同一 IP 合并查询；结果在本页复用。" disabled={!pending.length || !!lookup.loading.length} onClick={() => void lookup.lookup(pending)}><MapPin size={14} aria-hidden="true" />批量获取地区</button>
    </div>
  );
}

export function RequestIPLookupError() {
  const lookup = useContext(IPLookupContext);
  return lookup?.error ? <p className="form-error" role="alert">{lookup.error}，可重新获取。</p> : null;
}

export default function RequestIPLocation({ ip, compact = false }: { ip?: string; compact?: boolean }) {
  const lookup = useContext(IPLookupContext);
  const location = ip ? lookup?.locations[ip] : undefined;
  const loading = ip && lookup?.loading.includes(ip);
  const place = !ip ? "未记录" : location ? <span className="request-ip-place" title={location}>{location}</span> : lookup ? <button className="text-button" type="button" disabled={!!lookup.loading.length} aria-label={`获取 ${ip} 的地区`} onClick={() => void lookup.lookup([ip])}>{loading ? "正在获取…" : "获取地区"}</button> : "未获取";
  if (compact) return <>
    <code className="request-cell-label" title={ip}>{ip || "未记录"}</code>
    {ip && <span className="table-sub request-client-location">{place}</span>}
  </>;
  return <>
    <span className="request-metric request-client-ip" title="按可信代理配置识别的客户端 IP">
      <span className="request-metric-icon"><Network size={16} aria-hidden="true" /></span>
      <span><small>请求 IP</small><strong className="request-ip-address"><code title={ip}>{ip || "未记录"}</code></strong></span>
    </span>
    <span className="request-metric request-client-location">
      <span className="request-metric-icon"><MapPin size={16} aria-hidden="true" /></span>
      <span><small>地区</small><strong>{place}</strong></span>
    </span>
  </>;
}
