export function selectionCheckboxState(selected: number, total: number) {
  return {
    checked: total > 0 && selected === total,
    indeterminate: selected > 0 && selected < total,
  };
}

export function toggleSelectedIDs(
  previous: number[],
  ids: number[],
  checked: boolean,
) {
  const next = new Set(previous);
  for (const id of ids) {
    if (checked) next.add(id);
    else next.delete(id);
  }
  return [...next];
}
