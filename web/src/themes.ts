const baseColors = {
  "--usage-secondary": "#84529e",
  "--bg": "#f9fafb",
  "--surface": "#ffffff",
  "--surface-alt": "#f3f4f6",
  "--surface-hover": "#eef2f7",
  "--text": "#050f1a",
  "--text-muted": "#5b616e",
  "--border": "#d1d5db",
  "--border-strong": "#818995",
  "--accent": "#0052ff",
  "--accent-hover": "#003ecb",
  "--accent-soft": "#edf3ff",
  "--accent-mid": "#b3caff",
  "--on-accent": "#ffffff",
  "--data-balance": "#08764a", "--data-balance-soft": "#e6f6ef",
  "--data-usage": "#673f9e", "--data-usage-soft": "#f0eafa",
  "--data-traffic": "#17677e", "--data-traffic-soft": "#e8f5f9",
  "--data-cost": "#8c4d10", "--data-cost-soft": "#fff4e4",
  "--success": "#08764a",
  "--success-soft": "#e6f6ef",
  "--success-indicator": "#05b169",
  "--warning": "#8c4d10",
  "--warning-soft": "#fff4e4",
  "--danger": "#b91f2d",
  "--danger-hover": "#9e1421",
  "--danger-soft": "#fdecee",
  "--on-danger": "#ffffff",
  "--info": "#17677e",
  "--info-soft": "#e8f5f9",
  "--purple": "#673f9e",
  "--purple-soft": "#f0eafa",
  "--code-key": "#0052ff",
  "--code-string": "#08764a",
  "--code-number": "#673f9e",
  "--code-literal": "#8c4d10",
  "--control-off": "#8a919e",
  "--shadow-color": "#050f1a0f",
  "--overlay": "#050f1a66",
  "--heatmap-0": "#edf0f4",
  "--heatmap-1": "#cfeaf1",
  "--heatmap-2": "#9bd3e0",
  "--heatmap-3": "#57a8bd",
  "--heatmap-4": "#17677e",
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
      "--bg": "#0d1520", "--surface": "#151f2d", "--surface-alt": "#1b2737", "--surface-hover": "#223246",
      "--text": "#f0f4fa", "--text-muted": "#b3bfce", "--border": "#334357", "--border-strong": "#6d7e95",
      "--accent": "#8bb5ff", "--accent-hover": "#b6d0ff", "--accent-soft": "#1b3458", "--accent-mid": "#416ba9", "--on-accent": "#081426",
      "--data-balance": "#68d8a7", "--data-balance-soft": "#18392f",
      "--data-usage": "#c7aaf5", "--data-usage-soft": "#30264b",
      "--data-traffic": "#84d2e5", "--data-traffic-soft": "#163743",
      "--data-cost": "#f6bf76", "--data-cost-soft": "#40301e",
      "--success": "#68d8a7", "--success-soft": "#18392f", "--warning": "#f6bf76", "--warning-soft": "#40301e",
      "--danger": "#ff9da8", "--danger-hover": "#ffc2c9", "--danger-soft": "#402632", "--on-danger": "#281016",
      "--info": "#84d2e5", "--info-soft": "#163743", "--purple": "#c7aaf5", "--purple-soft": "#30264b",
      "--code-key": "#8bb5ff", "--code-string": "#68d8a7", "--code-number": "#c7aaf5", "--code-literal": "#f6bf76",
      "--control-off": "#56677d", "--shadow-color": "#00000025", "--overlay": "#00000080",
      "--heatmap-0": "#233147", "--heatmap-1": "#214759", "--heatmap-2": "#2d7186", "--heatmap-3": "#50a3bc", "--heatmap-4": "#84d2e5",
    },
  },
] as const;

export const dataTones = ["balance", "usage", "traffic", "cost"] as const;
export type DataTone = typeof dataTones[number] | "danger";
export const themeModes = [
  { id: "light", name: "浅色" },
  { id: "dark", name: "深色" },
  { id: "system", name: "跟随系统", description: "随设备外观自动切换" },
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
    document.querySelector('meta[name="theme-color"]')?.setAttribute("content", theme.colors["--surface"]);
  };
  update();
  try { localStorage.setItem(themeStorageKey, mode); } catch { /* 浏览器禁用存储时仍可切换当前页面。 */ }
  if (mode === "system") {
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }
}
