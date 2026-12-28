export type Channel = {
  channel_id: number; name: string; attempts: number; failures: number; cancelled: number;
  rate_limits: number; rate_limit_percent: number; p95_first_token_ms: number | null;
  longest_failure_streak: number; hourly_attempts: number[]; hourly_failures: number[];
};

export type ChannelReport = { data_warning?: string; coverage_days: number; truncated: boolean; coverage: string; channels: Channel[] };

function peakHour(channel: Channel) {
  const count = Math.max(0, ...channel.hourly_attempts);
  if (!count) return "—";
  const hour = channel.hourly_attempts.indexOf(count);
  const failures = channel.hourly_failures[hour];
  return `${String(hour).padStart(2, "0")}:00 · ${count} 次${failures ? `，失败 ${failures}` : ""}`;
}

export default function ChannelTrends({ channels }: { channels: Channel[] }) {
  return <div className="table-scroll channel-trends"><table>
    <thead><tr><th>渠道</th><th>尝试</th><th>首字 P95</th><th>失败</th><th>取消</th><th>429 频率</th><th>最长连续失败</th><th>高峰时段</th></tr></thead>
    <tbody>
      {channels.map(ch => <tr key={ch.channel_id}>
        <td>{ch.name || `渠道 #${ch.channel_id}`}</td>
        <td>{ch.attempts}</td>
        <td>{ch.p95_first_token_ms == null ? "—" : `${ch.p95_first_token_ms} ms`}</td>
        <td>{ch.failures}</td><td>{ch.cancelled}</td>
        <td>{ch.attempts === ch.cancelled ? "—" : `${ch.rate_limits} · ${ch.rate_limit_percent.toFixed(1)}%`}</td>
        <td>{ch.longest_failure_streak}</td><td>{peakHour(ch)}</td>
      </tr>)}
      {!channels.length && <tr><td colSpan={8}>当前周期没有上游尝试摘要</td></tr>}
    </tbody>
  </table></div>;
}
