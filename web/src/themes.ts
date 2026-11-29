const baseColors = {
  "--usage-secondary": "#8f58a6",
  "--bg": "#f3f4f6",
  "--surface": "#ffffff",
  "--surface-alt": "#f5f6f8",
  "--surface-hover": "#e9edf3",
  "--text": "#20252d",
  "--text-muted": "#5a626e",
  "--chrome-tint": "#f9fafced",
  "--chrome-edge": "#e1e4eb",
  "--chrome-text": "#20252d",
  "--chrome-muted": "#515c6b",
  "--chrome-accent": "#245fc8",
  "--chrome-success": "#0f735e",
  "--chrome-warning": "#a35208",
  "--chrome-danger": "#b93647",
  "--chrome-purple": "#7850b5",
  "--border": "#e1e4eb",
  "--border-strong": "#8993a3",
  "--accent": "#245fc8",
  "--accent-hover": "#194ba3",
  "--accent-soft": "#e8effc",
  "--accent-mid": "#adc3ea",
  "--on-accent": "#ffffff",
  "--data-balance": "#0f735e", "--data-balance-soft": "#e5f3ee",
  "--data-usage": "#7850b5", "--data-usage-soft": "#f0eafa",
  "--data-traffic": "#245fc8", "--data-traffic-soft": "#e8effc",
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
  "--info": "#245fc8",
  "--info-soft": "#e8effc",
  "--purple": "#7850b5",
  "--purple-soft": "#f0eafa",
  "--code-key": "#245fc8",
  "--code-string": "#0f735e",
  "--code-number": "#7850b5",
  "--code-literal": "#a35208",
  "--sidebar-bg": "#f7f8fa",
  "--sidebar-text": "#20252d",
  "--sidebar-muted": "#515c6b",
  "--sidebar-active": "#e8effc",
  "--sidebar-active-text": "#245fc8",
  "--sidebar-hover": "#e9edf3",
  "--sidebar-accent": "#005bbb",
  "--sidebar-border": "#dedee3",
  "--sidebar-online": "#0f735e",
  "--control-off": "#7b8795",
  "--shadow-color": "#1829450a",
  "--overlay": "#10182066",
  "--heatmap-0": "#e4e8ed",
  "--heatmap-1": "#cbdcf6",
  "--heatmap-2": "#9cbaea",
  "--heatmap-3": "#5c8bd3",
  "--heatmap-4": "#1f60c4",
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
      "--bg": "#14161a", "--surface": "#202329", "--surface-alt": "#292d35", "--surface-hover": "#303641",
      "--text": "#f3f4f7", "--text-muted": "#b6bdc9", "--border": "#363c46", "--border-strong": "#737f92",
      "--chrome-tint": "#1d2128f0", "--chrome-edge": "#363c46",
      "--chrome-text": "#f3f4f7", "--chrome-muted": "#bec7d5", "--chrome-accent": "#8bb6ff",
      "--chrome-success": "#75d2b6", "--chrome-warning": "#f2b772", "--chrome-danger": "#ff9fac", "--chrome-purple": "#c2a2f4",
      "--accent": "#8bb6ff", "--accent-hover": "#b7d0ff", "--accent-soft": "#24344f", "--accent-mid": "#507ab6", "--on-accent": "#111b2d",
      "--data-balance": "#75d2b6", "--data-balance-soft": "#183b32",
      "--data-usage": "#c2a2f4", "--data-usage-soft": "#352948",
      "--data-traffic": "#8bb6ff", "--data-traffic-soft": "#24344f",
      "--data-cost": "#f2b772", "--data-cost-soft": "#432f1d",
      "--success": "#75d2b6", "--success-soft": "#183b32", "--warning": "#f2b772", "--warning-soft": "#432f1d", "--on-warning": "#101217",
      "--danger": "#ff9fac", "--danger-hover": "#ffc1c9", "--danger-soft": "#452730", "--on-danger": "#281016",
      "--info": "#8bb6ff", "--info-soft": "#24344f", "--purple": "#c2a2f4", "--purple-soft": "#352948",
      "--code-key": "#8bb6ff", "--code-string": "#75d2b6", "--code-number": "#c2a2f4", "--code-literal": "#f2b772",
      "--sidebar-bg": "#1d2128", "--sidebar-text": "#f3f4f7", "--sidebar-muted": "#bec7d5",
      "--sidebar-active": "#24344f", "--sidebar-active-text": "#8bb6ff", "--sidebar-hover": "#303641", "--sidebar-accent": "#a9caff", "--sidebar-border": "#414147",
      "--sidebar-online": "#75d2b6", "--control-off": "#526070", "--shadow-color": "#00000025", "--overlay": "#00000080",
      "--heatmap-0": "#22262d", "--heatmap-1": "#253957", "--heatmap-2": "#355888", "--heatmap-3": "#4c7bc0", "--heatmap-4": "#8ab0ff",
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
