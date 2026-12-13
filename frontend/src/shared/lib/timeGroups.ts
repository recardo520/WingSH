import { tr } from "../i18n/index.ts";

export type DateBucket = "today" | "yesterday" | "earlier";

export function dateBucketLabel(bucket: DateBucket): string {
  switch (bucket) {
    case "today":
      return tr("今天", "Today");
    case "yesterday":
      return tr("昨天", "Yesterday");
    case "earlier":
      return tr("更早", "Earlier");
  }
}

export function dateBucketFor(iso: string): DateBucket {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "earlier";
  const now = new Date();
  const startToday = new Date(
    now.getFullYear(),
    now.getMonth(),
    now.getDate(),
  ).getTime();
  const startYesterday = startToday - 86_400_000;
  const ts = d.getTime();
  if (ts >= startToday) return "today";
  if (ts >= startYesterday) return "yesterday";
  return "earlier";
}

export function groupByDateBucket<T>(
  items: T[],
  getDate: (item: T) => string,
): { bucket: DateBucket; items: T[] }[] {
  const order: DateBucket[] = ["today", "yesterday", "earlier"];
  const map = new Map<DateBucket, T[]>();
  for (const item of items) {
    const b = dateBucketFor(getDate(item));
    const list = map.get(b);
    if (list) list.push(item);
    else map.set(b, [item]);
  }
  const out: { bucket: DateBucket; items: T[] }[] = [];
  for (const bucket of order) {
    const list = map.get(bucket);
    if (list && list.length > 0) out.push({ bucket, items: list });
  }
  return out;
}
