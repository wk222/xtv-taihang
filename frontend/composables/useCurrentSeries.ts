/**
 * 【太行二开】「当前系列」：创造页选了系列之后，新建的项目会放进这个系列并领下一个集号，
 * 智能体第一轮就读得到系列设定（角色卡、记忆、圣经）。
 *
 * 记在 localStorage：连续创作多集时不用每次重选。选中的系列被删掉后，由选择器在加载列表时清掉。
 */
export type CurrentSeries = { id: string; name: string };

const STORAGE_KEY = "xtv:current-series";

export function useCurrentSeries() {
  const current = useState<CurrentSeries | null>("xtv-current-series", () => null);
  const loaded = useState("xtv-current-series-loaded", () => false);

  if (import.meta.client && !loaded.value) {
    loaded.value = true;
    try {
      const raw = JSON.parse(localStorage.getItem(STORAGE_KEY) ?? "null") as Partial<CurrentSeries> | null;
      if (raw && typeof raw.id === "string" && /^[0-9]+$/.test(raw.id) && typeof raw.name === "string") {
        current.value = { id: raw.id, name: raw.name };
      }
    } catch {
      // 存的东西坏了：当作没选
    }
  }

  function select(next: CurrentSeries | null) {
    current.value = next;
    if (!import.meta.client) return;
    if (next) localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
    else localStorage.removeItem(STORAGE_KEY);
  }

  return { current, select };
}
