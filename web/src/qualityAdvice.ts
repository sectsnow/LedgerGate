import type { AttemptQuality, Route } from "./api";

export function recommendRouteOrder(routes: Route[], attempts: AttemptQuality[]) {
  const eligible = routes.flatMap(route => {
    const stats = attempts.find(row => row.channel_id === route.channel_id && row.upstream_model === route.model);
    if (route.id == null || !stats || stats.attempts - stats.cancelled < 20) return [];
    return [{ route, stats, successRate: stats.successes / (stats.attempts - stats.cancelled) }];
  });
  if (eligible.length < 2) return null;

  function similarLoad(metric: "input_tokens" | "output_tokens") {
    const loads = eligible.map(({ stats }) => stats[metric] / stats.attempts);
    return Math.max(...loads) <= Math.min(...loads) * 1.2;
  }
  const compareCost = eligible.every(({ stats }) => stats.known_costs === stats.attempts && stats.input_tokens + stats.output_tokens > 0)
    && similarLoad("input_tokens") && similarLoad("output_tokens");
  const eligibleIDs = new Set(eligible.map(({ route }) => route.id));
  const latency = (stats: AttemptQuality) => stats.average_first_token_ms ?? Infinity;
  const cacheHit = (stats: AttemptQuality) => stats.cache_input_tokens > 0 ? stats.cache_read_tokens / stats.cache_input_tokens : -1;
  eligible.sort((left, right) => right.successRate - left.successRate
    || latency(left.stats) - latency(right.stats) || cacheHit(right.stats) - cacheHit(left.stats)
    || (compareCost ? left.stats.cost_micros / left.stats.attempts - right.stats.cost_micros / right.stats.attempts : 0));
  let index = 0;
  return { routes: routes.map(route => eligibleIDs.has(route.id) ? eligible[index++].route : route), compareCost };
}
