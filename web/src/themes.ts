const baseColors = {
  "--usage-secondary": "#84529e",
  "--bg": "#f7f6f3",
  "--surface": "#ffffff",
  "--surface-alt": "#f1efeb",
  "--surface-hover": "#ebe8e2",
  "--text": "#19191f",
  "--text-muted": "#575561",
  "--chrome-tint": "#fdfcfaf0",
  "--chrome-edge": "#e4e0d9",
  "--chrome-text": "#19191f",
  "--chrome-muted": "#575561",
  "--chrome-accent": "#344bdc",
  "--chrome-success": "#0f735e",
  "--chrome-warning": "#a35208",
  "--chrome-danger": "#b93647",
  "--chrome-purple": "#6d43b6",
  "--border": "#e5e1db",
  "--border-strong": "#8a8591",
  "--accent": "#344bdc",
  "--accent-hover": "#293ab9",
  "--accent-soft": "#eceeff",
  "--accent-mid": "#b5bff6",
  "--on-accent": "#ffffff",
  "--data-balance": "#0f735e", "--data-balance-soft": "#e5f3ee",
  "--data-usage": "#6d43b6", "--data-usage-soft": "#f0eafa",
  "--data-traffic": "#344bdc", "--data-traffic-soft": "#eceeff",
  "--data-cost": "#a35208", "--data-cost-soft": "#fff0e0",
  "--success": "#0f735e",
  "--success-soft": "#e5f3ee",
  "--warning": "#a35208",
  "--warning-soft": "#fff0e0",
  "--on-warning": "#ffffff",
  "--danger": "#b93647",
  "--danger-hover": "#9e2b3b",
  "--danger-soft": "#fdebee",
  "--on-danger": "#ffffff",
  "--info": "#344bdc",
  "--info-soft": "#eceeff",
  "--purple": "#6d43b6",
  "--purple-soft": "#f0eafa",
  "--code-key": "#344bdc",
  "--code-string": "#0f735e",
  "--code-number": "#6d43b6",
  "--code-literal": "#a35208",
  "--sidebar-bg": "#f1efeb",
  "--sidebar-text": "#19191f",
  "--sidebar-muted": "#575561",
  "--sidebar-active": "#e4e8ff",
  "--sidebar-active-text": "#344bdc",
  "--sidebar-hover": "#eae7e1",
  "--sidebar-accent": "#344bdc",
  "--sidebar-border": "#e0dcd5",
  "--sidebar-online": "#0f735e",
  "--control-off": "#7b8795",
  "--shadow-color": "#27213b0a",
  "--overlay": "#10182066",
  "--heatmap-0": "#eeeae5",
  "--heatmap-1": "#dce2ff",
  "--heatmap-2": "#abb9f7",
  "--heatmap-3": "#7086eb",
  "--heatmap-4": "#344bdc",
};

export const themes = [
  {
    id: "light", scheme: "light",
    colors: baseColors,
  },
  {
    id: "dark", scheme: "dark",
    colors: {
      ...baseColors,
      "--usage-secondary": "#dbaae8",
      "--bg": "#17171e", "--surface": "#212128", "--surface-alt": "#2a2933", "--surface-hover": "#32313e",
      "--text": "#f4f2f8", "--text-muted": "#bdbac8", "--border": "#383640", "--border-strong": "#777484",
      "--chrome-tint": "#22212cf0", "--chrome-edge": "#3a3846",
      "--chrome-text": "#f4f2f8", "--chrome-muted": "#bdbac8", "--chrome-accent": "#a8b7ff",
      "--chrome-success": "#75d2b6", "--chrome-warning": "#f2b772", "--chrome-danger": "#ff9fac", "--chrome-purple": "#c2a2f4",
      "--accent": "#a8b7ff", "--accent-hover": "#c3ceff", "--accent-soft": "#2d3457", "--accent-mid": "#5c6eb5", "--on-accent": "#14182e",
      "--data-balance": "#75d2b6", "--data-balance-soft": "#183b32",
      "--data-usage": "#c2a2f4", "--data-usage-soft": "#352948",
      "--data-traffic": "#a8b7ff", "--data-traffic-soft": "#2d3457",
      "--data-cost": "#f2b772", "--data-cost-soft": "#432f1d",
      "--success": "#75d2b6", "--success-soft": "#183b32", "--warning": "#f2b772", "--warning-soft": "#432f1d", "--on-warning": "#101217",
      "--danger": "#ff9fac", "--danger-hover": "#ffc1c9", "--danger-soft": "#452730", "--on-danger": "#281016",
      "--info": "#a8b7ff", "--info-soft": "#2d3457", "--purple": "#c2a2f4", "--purple-soft": "#352948",
      "--code-key": "#a8b7ff", "--code-string": "#75d2b6", "--code-number": "#c2a2f4", "--code-literal": "#f2b772",
      "--sidebar-bg": "#1d1d25", "--sidebar-text": "#f4f2f8", "--sidebar-muted": "#bdbac8",
      "--sidebar-active": "#2d3457", "--sidebar-active-text": "#a8b7ff", "--sidebar-hover": "#32313e", "--sidebar-accent": "#a8b7ff", "--sidebar-border": "#383640",
      "--sidebar-online": "#75d2b6", "--control-off": "#526070", "--shadow-color": "#00000025", "--overlay": "#00000080",
      "--heatmap-0": "#2a2933", "--heatmap-1": "#30395d", "--heatmap-2": "#414f8a", "--heatmap-3": "#667ad4", "--heatmap-4": "#a8b7ff",
    },
  },
] as const;

export const dataTones = ["balance", "usage", "traffic", "cost"] as const;
export type DataTone = typeof dataTones[number] | "danger";
export const themeModes = [
  { id: "light", name: "浅色", description: "始终使用浅色界面。" },
  { id: "dark", name: "深色", description: "始终使用深色界面。" },
  { id: "system", name: "跟随系统", description: "随系统外观自动切换浅色与深色。" },
] as const;
export type ThemeMode = typeof themeModes[number]["id"];
export const themeStorageKey = "ledgergate-theme";

export function normalizeTheme(value: string | null): ThemeMode {
  if (value === "light" || value === "dark" || value === "system") return value;
  if (value === "night") return "dark";
  if (value === "blue" || value === "green" || value === "amber") return "light";
  return "system";
}

export function getTheme(mode: string | null, systemDark = false) {
  const normalized = normalizeTheme(mode);
  return themes[normalized === "dark" || normalized === "system" && systemDark ? 1 : 0];
}

export function readTheme(): ThemeMode {
  try { return normalizeTheme(localStorage.getItem(themeStorageKey)); }
  catch { return "system"; }
}

export function applyTheme(mode: ThemeMode) {
  const media = window.matchMedia("(prefers-color-scheme: dark)");
  const update = () => {
    const theme = getTheme(mode, media.matches);
    const root = document.documentElement;
    for (const [key, value] of Object.entries(theme.colors)) root.style.setProperty(key, value);
    root.dataset.theme = theme.id;
    root.dataset.themeMode = mode;
    root.style.colorScheme = theme.scheme;
    document.querySelector('meta[name="theme-color"]')?.setAttribute("content", theme.colors["--sidebar-bg"]);
  };
  update();
  try { localStorage.setItem(themeStorageKey, mode); } catch { /* 浏览器禁用存储时仍可切换当前页面。 */ }
  if (mode === "system") {
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }
}
