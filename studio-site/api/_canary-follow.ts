// 咬餌後跟著記錄 1 小時，跟 sec.seikai.dev（trace-demo src/lib/canary-follow.ts）同一套算法與 cookie。
// 雜湊編號 = HMAC(CANARY_ACTOR_KEY, TLS 指紋 + 瀏覽器識別 + 語言設定 + 來源位址)，密鑰只在伺服器，
// 原始碼公開也推不回特徵；各站共用同一把，跨站才對得起來。標記不進資料庫（每個請求查資料庫會吃光
// 免費方案的運算時數），放在兩個地方：
// 1. 執行個體的記憶體。Routing Middleware（middleware.ts）與 Functions（api/）是不同執行個體，
//    記憶體不共用，各自只認得自己看過咬餌的人
// 2. 咬餌回應帶的 cookie（網域 .seikai.dev），middleware 主要靠它認人；不留 cookie 的工具只有
//    剛好落在同一個 middleware 執行個體時才跟得到

const FOLLOW_MS = 60 * 60 * 1000;
const MAX_MARKS = 5000;
// 名稱避開各站自己的登入 cookie
const COOKIE = "_cv";
// 戰情頁即時檢測會故意去拿誘餌，標記它只會記到自己，不標
const NO_MARK_UAS = new Set(["trace-demo-security-self-check"]);

const marks = new Map<string, number>();
const encoder = new TextEncoder();
let keyCache: { raw: string; key: CryptoKey } | null = null;

function secret(): string {
  return (process.env.CANARY_ACTOR_KEY ?? "").trim();
}

async function hmacHex(raw: string, message: string): Promise<string> {
  if (keyCache?.raw !== raw) {
    const key = await crypto.subtle.importKey("raw", encoder.encode(raw), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
    keyCache = { raw, key };
  }
  const sig = await crypto.subtle.sign("HMAC", keyCache.key, encoder.encode(message));
  return Array.from(new Uint8Array(sig), (b) => b.toString(16).padStart(2, "0")).join("");
}

/** 雜湊編號，16 個十六進位字元。沒有密鑰回空字串（不跟著記）。 */
export async function actorId(headers: Headers, ip: string): Promise<string> {
  const raw = secret();
  if (!raw) return "";
  const material = [
    headers.get("x-vercel-ja4-digest") ?? "",
    headers.get("user-agent") ?? "",
    headers.get("accept-language") ?? "",
    ip,
  ].join("\n");
  return (await hmacHex(raw, `actor\n${material}`)).slice(0, 16);
}

export function shouldMark(ua: string): boolean {
  return !NO_MARK_UAS.has(ua);
}

export function mark(actor: string): void {
  if (!actor) return;
  const now = Date.now();
  if (marks.size >= MAX_MARKS) {
    for (const [k, until] of marks) if (until <= now) marks.delete(k);
    if (marks.size >= MAX_MARKS) marks.delete(marks.keys().next().value as string);
  }
  marks.set(actor, now + FOLLOW_MS);
}

export function hasMarks(): boolean {
  return marks.size > 0;
}

export function isMarked(actor: string): boolean {
  const until = marks.get(actor);
  if (until === undefined) return false;
  if (until <= Date.now()) {
    marks.delete(actor);
    return false;
  }
  return true;
}

/** 咬餌回應要帶的 Set-Cookie。網域是 seikai.dev 底下才設成整個網域共用。 */
export async function markCookie(actor: string, host: string): Promise<string> {
  const raw = secret();
  if (!raw || !actor) return "";
  const exp = (Date.now() + FOLLOW_MS).toString(36);
  const sig = (await hmacHex(raw, `cookie\n${actor}\n${exp}`)).slice(0, 16);
  const domain = host === "seikai.dev" || host.endsWith(".seikai.dev") ? "; Domain=.seikai.dev" : "";
  return `${COOKIE}=${actor}.${exp}.${sig}; Max-Age=3600; Path=/${domain}; HttpOnly; Secure; SameSite=Lax`;
}

/** 讀 cookie 裡的編號，簽章不對或過期回空字串。 */
export async function cookieActor(cookieHeader: string | null): Promise<string> {
  const raw = secret();
  if (!raw || !cookieHeader) return "";
  const m = cookieHeader.match(/(?:^|;\s*)_cv=([0-9a-f]{16})\.([0-9a-z]{1,12})\.([0-9a-f]{16})(?:;|$)/);
  if (!m) return "";
  const [, actor, exp, sig] = m;
  if (parseInt(exp, 36) <= Date.now()) return "";
  const want = (await hmacHex(raw, `cookie\n${actor}\n${exp}`)).slice(0, 16);
  return sameHex(want, sig) ? actor : "";
}

/** 固定時間比對：逐字比完才回答，不讓人從回應時間一碼一碼猜出簽章 */
function sameHex(a: string, b: string): boolean {
  if (a.length !== b.length) return false;
  let diff = 0;
  for (let i = 0; i < a.length; i++) diff |= a.charCodeAt(i) ^ b.charCodeAt(i);
  return diff === 0;
}

/** Functions 咬餌處用（Node 的標頭先攤平）：算編號，要標記就記進記憶體並回 Set-Cookie 值。 */
export async function biteFromNode(flat: Record<string, string | undefined>): Promise<{ actor: string; cookie: string }> {
  const headers = new Headers();
  for (const [k, v] of Object.entries(flat)) if (v !== undefined) headers.set(k, v);
  const actor = await actorId(headers, flat["x-real-ip"] ?? "");
  if (!actor || !shouldMark(flat["user-agent"] ?? "")) return { actor, cookie: "" };
  mark(actor);
  return { actor, cookie: await markCookie(actor, (flat.host ?? "").replace(/:\d+$/, "")) };
}
