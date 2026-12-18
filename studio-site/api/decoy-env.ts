import type { IncomingMessage, ServerResponse } from "node:http";
import { decoyEnv, readCanary, recordCanaryEvent } from "./_canary.js";

/* /.env 誘餌。vercel.json 把 /.env 改寫到這裡，回一份假的設定檔，有金絲雀才放 API_KEY。
   每次被讀都先寫一列紀錄。 */
export default async function handler(req: IncomingMessage, res: ServerResponse) {
  const canary = readCanary(process.env.SCANNER_CANARY, process.env.ORIGIN_KEY ?? "");
  await recordCanaryEvent({
    kind: "decoy",
    channel: "",
    // 來源位址取平台接上的 x-real-ip，不取客戶端能自己填的 x-forwarded-for 最左段；整條轉送鏈另外存
    ip: String(req.headers["x-real-ip"] ?? ""),
    chain: String(req.headers["x-forwarded-for"] ?? ""),
    method: req.method ?? "GET",
    path: "/.env",
    ua: String(req.headers["user-agent"] ?? ""),
  }, canary);
  res.statusCode = 200;
  res.setHeader("content-type", "text/plain; charset=utf-8");
  res.setHeader("cache-control", "no-store");
  res.end(decoyEnv(canary, `https://${req.headers.host ?? ""}/api/backend/api`));
}
