import { useState } from "react";
import { ChevronRight, LoaderCircle } from "lucide-react";
import { ChannelSelection } from "./ChannelBatch";
import ChannelModelSync from "./ChannelModelSync";
import {
  api,
  channelEnabled,
  type AccountRow,
  type Channel,
  type ChannelRow,
  type ModelGenerationResult,
} from "./api";
import { groupChannelsByAccount } from "./generateModelChannels";
import { toggleSelectedIDs } from "./channelSelection";

export default function GenerateModels({
  channels,
  accounts,
  close,
  synced,
  generated,
}: {
  channels: ChannelRow[];
  accounts: AccountRow[];
  close: () => void;
  synced: (count: number) => Promise<void>;
  generated: (result: ModelGenerationResult) => Promise<void>;
}) {
  const available = channels.filter(channelEnabled);
  const availableIDs = available.map(({ channel }) => channel.id);
  const [selected, setSelected] = useState(availableIDs);
  const [busy, setBusy] = useState(false);
  const [syncing, setSyncing] = useState<Channel[] | null>(null);
  const [error, setError] = useState("");
  const [result, setResult] = useState<ModelGenerationResult | null>(null);
  const groups = groupChannelsByAccount(channels, accounts);
  const availableIDSet = new Set(availableIDs);
  const selectedIDs = selected.filter((id) => availableIDSet.has(id));
  const canGenerate = !busy && selectedIDs.length > 0 && selectedIDs.length <= 100;

  if (syncing) {
    return <ChannelModelSync channels={syncing} busy={busy} setBusy={setBusy} close={() => setSyncing(null)} saved={synced} />;
  }

  return (
    <form
      onSubmit={async (event) => {
        event.preventDefault();
        if (!canGenerate) return;
        setBusy(true);
        setError("");
        setResult(null);
        try {
          const value = await api<ModelGenerationResult>(
            "/groups/generate",
            "POST",
            {
              channel_ids: selectedIDs,
              use_saved_models: true,
            },
          );
          setResult(value);
          await generated(value);
          if (value.failures.length === 0) close();
        } catch (error) {
          setError((error as Error).message);
        } finally {
          setBusy(false);
        }
      }}
    >
      <p className="field-hint generate-models-description">
        使用所选渠道已保存的模型列表，尚未获取过列表的渠道会自动同步。新模型默认手动选择第一条路由，可在模型列表切换使用的上游。
      </p>
      <div className="list-toolbar">
        <label className="checkbox">
          <ChannelSelection
            label="全选可用渠道"
            selected={selectedIDs.length}
            total={available.length}
            disabled={busy}
            toggle={(checked) => setSelected(checked ? availableIDs : [])}
          />
          全选可用渠道
        </label>
        <span>
          已选 {selectedIDs.length} / {available.length} 个可用渠道
        </span>
      </div>
      <div className="generate-channel-list">
        {groups.map((group) => {
          const selectable = group.rows.filter(channelEnabled);
          const groupSelected = selectable.filter(({ channel }) => selectedIDs.includes(channel.id)).length;
          return (
            <details className="generate-channel-group" key={group.key}>
              <summary className="generate-channel-group-summary">
                <strong>
                  <ChevronRight size={16} className="channel-group-chevron" aria-hidden="true" />
                  {group.name}
                </strong>
                <span>已选 {groupSelected} / {selectable.length} 个可用渠道</span>
              </summary>
              <div className="generate-channel-group-selection">
                <label className="checkbox">
                  <ChannelSelection
                    label={`选择${group.name}的全部可用渠道`}
                    selected={groupSelected}
                    total={selectable.length}
                    disabled={busy}
                    toggle={(checked) => setSelected((previous) => toggleSelectedIDs(
                      previous,
                      selectable.map(({ channel }) => channel.id),
                      checked,
                    ))}
                  />
                  全选本组可用渠道
                </label>
              </div>
              <div className="generate-channel-group-rows">
                {group.rows.map((row) => {
                  const channel = row.channel;
                  return (
                    <label className="checkbox generate-channel-row" key={channel.id}>
                      <input
                        type="checkbox"
                        checked={selectedIDs.includes(channel.id)}
                        disabled={busy || !channelEnabled(row)}
                        onChange={(event) => setSelected((previous) => toggleSelectedIDs(
                          previous,
                          [channel.id],
                          event.target.checked,
                        ))}
                      />
                      <span>
                        <strong>{channel.name}</strong>
                        <small>{channel.base_url}</small>
                        {row.monitoring_paused && <small>账户监控已停止，关联渠道暂停</small>}
                        {!row.monitoring_paused && !channel.enabled && <small>已停用</small>}
                      </span>
                    </label>
                  );
                })}
              </div>
            </details>
          );
        })}
        {channels.length === 0 && (
          <div className="empty">请先添加或导入转发渠道。</div>
        )}
      </div>
      {error && (
        <p className="form-error" role="alert">
          {error}
        </p>
      )}
      {result && result.failures.length > 0 && (
        <div className="generation-failures" role="status">
          <p>
            已新增 {result.created_models} 个模型、{result.added_routes}{" "}
            条路由。以下渠道可检查后重试。
          </p>
          <ul>
            {result.failures.map((failure) => (
              <li key={failure.channel_id}>
                <strong>{failure.name}</strong> · {failure.message}
              </li>
            ))}
          </ul>
        </div>
      )}
      <div className="form-footer">
        <button
          type="button"
          className="secondary"
          disabled={busy}
          onClick={close}
        >
          关闭
        </button>
        <button
          type="button"
          className="secondary"
          disabled={!canGenerate}
          onClick={() => setSyncing(available.filter(({ channel }) => selectedIDs.includes(channel.id)).map(({ channel }) => channel))}
        >
          生成前同步模型
        </button>
        <button
          type="submit"
          className="primary"
          disabled={!canGenerate}
        >
          {busy && <LoaderCircle size={16} className="spin" />}
          {busy ? "正在生成" : "生成模型路由"}
        </button>
      </div>
      {selectedIDs.length > 100 && (
        <p className="form-error">每次最多选择 100 条渠道。</p>
      )}
    </form>
  );
}
