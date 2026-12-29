import { chatgpt } from "./chatgpt";
import { deepseek } from "./deepseek";
import type { Site } from "./site";

const SITES: Record<string, Site> = { "chatgpt.com": chatgpt, "chat.deepseek.com": deepseek };

export const siteOf = (hostname: string): Site | undefined => SITES[hostname];
