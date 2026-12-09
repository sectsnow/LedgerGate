const baseColors = {
	"--usage-secondary": "#7c3aed",
	"--bg": "#fafafa",
  "--surface": "#ffffff",
	"--surface-alt": "#f4f4f7",
	"--surface-hover": "#ededf2",
	"--text": "#0a0a0a",
	"--text-muted": "#6b6b6b",
	"--border": "#e8e8ec",
	"--border-strong": "#878796",
	"--indigo": "#6366f1",
	"--accent": "#4f46e5",
	"--accent-hover": "#4338ca",
	"--accent-soft": "#eef0ff",
	"--accent-mid": "#c7c9fa",
  "--on-accent": "#fafafa",
  "--primary-fill": "#575adf",
  "--primary-fill-hover": "#4f46e5",
  "--danger-fill": "#dc2626",
  "--danger-fill-hover": "#b91c1c",
	"--data-balance": "#047857", "--data-balance-soft": "#ecfdf5",
	"--data-usage": "#7c3aed", "--data-usage-soft": "#f5f3ff",
	"--data-traffic": "#28558a", "--data-traffic-soft": "#edf4fc",
	"--data-cost": "#92400e", "--data-cost-soft": "#fffbeb",
	"--success": "#047857",
	"--success-soft": "#ecfdf5",
	"--success-indicator": "#10b981",
	"--warning": "#92400e",
	"--warning-soft": "#fffbeb",
	"--danger": "#b91c1c",
	"--danger-hover": "#991b1b",
	"--danger-soft": "#fef2f2",
  "--on-danger": "#ffffff",
	"--info": "#1d4ed8",
	"--info-soft": "#eff6ff",
	"--purple": "#7c3aed",
	"--purple-soft": "#f5f3ff",
	"--code-key": "#1d4ed8",
	"--code-string": "#15803d",
	"--code-number": "#7c3aed",
	"--code-literal": "#854d0e",
	"--control-off": "#878796",
	"--shadow-color": "#0a0a0a14",
	"--overlay": "#15151c66",
	"--heatmap-0": "#f4f4f5",
	"--heatmap-1": "#dbeafe",
	"--heatmap-2": "#93c5fd",
	"--heatmap-3": "#3b82f6",
	"--heatmap-4": "#1d4ed8",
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
		"--usage-secondary": "#e9d5ff",
		"--bg": "#141418", "--surface": "#1c1c22", "--surface-alt": "#24242c", "--surface-hover": "#30303a",
		"--text": "#f5f5f7", "--text-muted": "#b3b3bd", "--border": "#35353f", "--border-strong": "#9191a1",
		"--indigo": "#a8abff", "--accent": "#a8abff", "--accent-hover": "#c2c4ff", "--accent-soft": "#2a2944", "--accent-mid": "#595887", "--on-accent": "#171720",
		"--primary-fill": "#a8abff", "--primary-fill-hover": "#c2c4ff",
		"--data-balance": "#86efac", "--data-balance-soft": "#153c31",
		"--data-usage": "#c4b5fd", "--data-usage-soft": "#3b2f5c",
		"--data-traffic": "#adcfff", "--data-traffic-soft": "#25354d",
		"--data-cost": "#fde68a", "--data-cost-soft": "#463018",
		"--success": "#86efac", "--success-soft": "#153c31", "--success-indicator": "#6ee7b7", "--warning": "#fde68a", "--warning-soft": "#463018",
		"--danger": "#fda4af", "--danger-hover": "#fecdd3", "--danger-soft": "#7f1d1d", "--on-danger": "#111827",
		"--info": "#93c5fd", "--info-soft": "#1e3a8a", "--purple": "#c4b5fd", "--purple-soft": "#3b2f5c",
		"--code-key": "#93c5fd", "--code-string": "#86efac", "--code-number": "#c4b5fd", "--code-literal": "#fde68a",
		"--control-off": "#9191a1", "--shadow-color": "#10101680", "--overlay": "#0c0c13b3",
		"--heatmap-0": "#273449", "--heatmap-1": "#164e63", "--heatmap-2": "#0e7490", "--heatmap-3": "#0891b2", "--heatmap-4": "#67e8f9",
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
