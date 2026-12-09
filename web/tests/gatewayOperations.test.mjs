import {test} from "node:test";
import assert from "node:assert/strict";
import {budgetMicros} from "../src/moneyInput.ts";
import {recommendRouteOrder} from "../src/qualityAdvice.ts";
import {qualityMetrics} from "../src/qualityMetrics.ts";
import {clientAddress, clientConfig} from "../src/clientSetup.ts";
test("美元预算精确转换，空白不限而零为零，拒绝非法或过大金额",()=>{
 assert.equal(budgetMicros(""),null);assert.equal(budgetMicros("0"),0);assert.equal(budgetMicros("1.000001"),1000001);
 for(const value of ["-1","NaN","1e5",".1","0.0000001","9007199254.740992"])assert.throws(()=>budgetMicros(value));
 assert.equal(budgetMicros("9007199254.740991"),Number.MAX_SAFE_INTEGER);
});
test("网页缓存和费用使用有效样本，零命中与历史未记录分开",()=>{
 const row={requests:10,unknown_costs:2,cost_micros:80000,cache_sample_requests:4,cache_sample_input_tokens:1000,cache_sample_read_tokens:900,cache_hit_requests:2,cache_write_sample_requests:1,observed_requests:5,first_attempt_successes:3};
 assert.deepEqual(qualityMetrics(row),{uncachedInput:100,cacheHitRate:90,cacheRequestRate:50,cacheCoverage:40,writeCoverage:10,firstSuccessRate:60,attemptCoverage:50,costCoverage:80,averageCost:.01});
 assert.equal(qualityMetrics({...row,cache_sample_read_tokens:0}).cacheHitRate,0);
 assert.equal(qualityMetrics({...row,cache_sample_input_tokens:0}).cacheHitRate,null);
 assert.equal(qualityMetrics({...row,cache_sample_requests:11}).cacheCoverage,null);
 assert.equal(qualityMetrics({...row,unknown_costs:10}).averageCost,null);
 const old=qualityMetrics({requests:10,unknown_costs:2,cost_micros:80000,observed_requests:0,first_attempt_successes:0});
 assert.equal(old.cacheHitRate,null);assert.equal(old.cacheCoverage,null);assert.equal(old.firstSuccessRate,null);
 assert.equal(qualityMetrics({...row,requests:0,unknown_costs:0}).costCoverage,null);
 const partial=qualityMetrics({...row,partial_costs:4,cost_partial_micros:20000});
 assert.equal(partial.costCoverage,40);
 assert.equal(partial.averageCost,.015);
});

test("优先级建议按逐次表现排序，保持样本不足的路由位置", () => {
 const routes=[1,2,3].map(id=>({id,channel_id:id,model:"upstream"}));
 const row=(id, samples, successes, cost)=>({channel_id:id,upstream_model:"upstream",attempts:samples,cancelled:0,successes,average_first_token_ms:400,cache_input_tokens:1000,cache_read_tokens:0,known_costs:samples,cost_micros:cost,input_tokens:2000,output_tokens:1000});
 const proposal=recommendRouteOrder(routes,[row(1,20,19,100),row(2,10,10,0),row(3,20,20,200)]);
 assert.deepEqual(proposal.routes.map(route=>route.id),[3,2,1]);
 assert.equal(proposal.compareCost,true);
 assert.equal(recommendRouteOrder(routes,[{...row(1,20,20,100),cancelled:1},row(2,10,10,0),row(3,20,20,200)]),null);
 const mismatch=recommendRouteOrder(routes,[row(1,20,20,200),{...row(3,20,20,0),input_tokens:4000}]);
 assert.equal(mismatch.compareCost,false);
 assert.deepEqual(mismatch.routes.map(route=>route.id),[1,2,3]);
});

test("客户端示例保留反代路径，只引用环境变量并转义模型名", () => {
 const host="https://gateway.example/gateway/v1/";
 assert.equal(clientAddress(host),"https://gateway.example/gateway");
 for (const input of ["file:///tmp/config","https://u:p@gateway.example","https://gateway.example?key=wrong"]) assert.equal(clientAddress(input),"");
 assert.match(clientConfig("Codex",host,"m"),/base_url = "https:\/\/gateway.example\/gateway\/v1"[\s\S]*wire_api = "responses"/);
 assert.match(clientConfig("Claude Code",host,"a'b"),/claude --model 'a'"'"'b'/);
 assert.match(clientConfig("OpenAI",host,"m"),/\/v1\/chat\/completions[\s\S]*\$LEDGERGATE_API_KEY/);
 assert.match(clientConfig("Gemini",host,"team/m"),/\/v1beta\/models\/team%2Fm:generateContent[\s\S]*x-goog-api-key: \$LEDGERGATE_API_KEY/);
});
