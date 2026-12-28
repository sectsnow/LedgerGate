import { useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { createPortal } from "react-dom";
import { ChevronDown } from "lucide-react";
import { requestOptionHeight, requestOptions, requestOptionWindow } from "./requestHistoryFilters";

type Props = { id?: string; label: string; all: string; values: string[]; selected: string; onChange: (value: string) => void };

export default function RequestFilterSelect(props: Props) {
  const { id, label, all, values, selected, onChange } = props;
  if (values.length > 200) return <SearchableFilter {...props} />;
  return <select id={id} aria-label={label} value={selected} onChange={event => onChange(event.target.value)}>
    {requestOptions(values, selected, "").map(value => <option key={value} value={value}>{value || all}</option>)}
  </select>;
}

function SearchableFilter({ id, label, all, values, selected, onChange }: Props) {
  const listId = useId();
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const [draft, setDraft] = useState<string | null>(null);
  const [highlight, setHighlight] = useState(0);
  const [scrollTop, setScrollTop] = useState(0);
  const open = draft != null;
  const options = useMemo(() => draft == null ? [] : requestOptions(values, selected, draft), [values, selected, draft]);
  const { start, end } = requestOptionWindow(options.length, scrollTop);

  useLayoutEffect(() => {
    if (!open) return;
    const menu = list.current!;
    const position = (event?: Event) => {
      if (event?.target === menu) return;
      const rect = input.current!.getBoundingClientRect();
      const width = Math.min(Math.max(rect.width, 288), document.documentElement.clientWidth - 16);
      const below = window.innerHeight - rect.bottom;
      const above = below < 268 && rect.top > below;
      menu.style.width = width + "px";
      menu.style.left = Math.max(8, Math.min(rect.left, document.documentElement.clientWidth - width - 8)) + "px";
      menu.style.maxHeight = Math.min(258, (above ? rect.top : below) - 12) + "px";
      menu.style.top = above ? "auto" : rect.bottom + 4 + "px";
      menu.style.bottom = above ? window.innerHeight - rect.top + 4 + "px" : "auto";
    };
    position();
    window.addEventListener("resize", position);
    window.addEventListener("scroll", position, true);
    return () => {
      window.removeEventListener("resize", position);
      window.removeEventListener("scroll", position, true);
    };
  }, [open]);

  function move(index: number) {
    const menu = list.current!;
    const next = Math.max(0, Math.min(index, options.length - 1));
    setHighlight(next);
    const top = next * requestOptionHeight;
    menu.scrollTop = Math.max(top + requestOptionHeight - menu.clientHeight, Math.min(menu.scrollTop, top));
    setScrollTop(menu.scrollTop);
  }
  useLayoutEffect(() => {
    if (open) move(draft ? 0 : options.indexOf(selected));
  }, [draft, selected, options.length]);

  function choose(value: string) {
    setDraft(null);
    onChange(value);
  }
  function navigate(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing) return;
    if (event.key === "Escape" && open) setDraft(null);
    else if (!open && (event.key === "ArrowDown" || event.key === "ArrowUp" || event.key === "Enter")) setDraft("");
    else if (!open) return;
    else if (event.key === "ArrowDown") move(highlight + 1);
    else if (event.key === "ArrowUp") move(highlight - 1);
    else if (event.key === "Home") move(0);
    else if (event.key === "End") move(options.length - 1);
    else if (event.key === "Enter" && options[highlight] != null) choose(options[highlight]);
    else return;
    event.preventDefault();
  }

  return <div className="request-filter-combo">
    <input ref={input} id={id} role="combobox" aria-label={label} aria-expanded={open} autoComplete="off"
      aria-autocomplete="list" aria-controls={open ? listId : undefined}
      aria-activedescendant={highlight >= start && highlight < end ? listId + "-" + highlight : undefined}
      value={draft ?? selected} title={selected || all} placeholder={open ? "输入关键字筛选" : all}
      onFocus={() => setDraft("")} onClick={() => { if (!open) setDraft(""); }} onBlur={() => setDraft(null)}
      onChange={event => setDraft(event.target.value)} onKeyDown={navigate} />
    <ChevronDown size={14} aria-hidden="true" />
    {open && createPortal(<div ref={list} id={listId} role="listbox" aria-label={label} className="request-filter-options"
      onMouseDown={event => event.preventDefault()} onScroll={event => setScrollTop(event.currentTarget.scrollTop)}>
      {!options.length && <div role="status">无匹配选项</div>}
      <div style={{ height: options.length * requestOptionHeight }}>
        {options.slice(start, end).map((value, offset) => {
          const index = start + offset;
          return <div key={value} id={listId + "-" + index} role="option" title={value || all}
            aria-selected={selected === value} aria-setsize={options.length} aria-posinset={index + 1}
            data-active={highlight === index} style={{ top: index * requestOptionHeight, height: requestOptionHeight }}
            onClick={event => { event.preventDefault(); choose(value); }}>{value || all}</div>;
        })}
      </div>
    </div>, document.body)}
  </div>;
}
