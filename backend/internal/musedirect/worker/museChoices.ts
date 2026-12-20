/** H53-04: only verified option widgets; no Muse ids, paths, state or executable payload leave main. */
export interface MuseChoice { options: string[] }
export function publicMuseText(text: string): string { return text.replace(/\[\[hatch_widget:[^\]\n]+\]\]/g, "").trim(); }
export function readMuseChoices(raw: unknown): MuseChoice[] {
  if (!Array.isArray(raw)) return [];
  const out: MuseChoice[] = [];
  for (const w of raw.slice(0, 20)) {
    if (!w || typeof w !== "object" || w.kind !== "option" || !w.data || !Array.isArray(w.data.options)) continue;
    const opts: unknown[] = w.data.options;
    if (!opts.length || opts.length > 20 || opts.some(x => typeof x !== "string" || !x.trim() || x.length > 2000)) continue;
    out.push({ options: [...new Set(opts as string[])] });
  }
  return out;
}
