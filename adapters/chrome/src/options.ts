import { DEFAULT_SETTINGS, type Settings } from "./protocol";

const form = document.querySelector("form")!;
const field = (name: keyof Settings) => form.elements.namedItem(name) as HTMLInputElement;

void chrome.storage.local.get("settings").then(({ settings }) => {
    const current = { ...DEFAULT_SETTINGS, ...settings as Partial<Settings> | undefined };
    field("host").value = current.host;
    field("computer").value = current.computer;
});
form.addEventListener("submit", (event) => {
    event.preventDefault();
    const settings: Settings = { host: field("host").value.trim(), computer: field("computer").value.trim() };
    void chrome.storage.local.set({ settings }).then(() => { form.querySelector("output")!.textContent = "已保存"; });
});
