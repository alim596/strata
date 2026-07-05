// Types mirroring the Go API, plus fetch helpers.

export interface RepoMeta {
  id: string;
  url: string;
  name: string;
  head: string;
  analyzedAt: number;
  commits: number;
  files: number;
  authors: number;
  spanDays: number;
}

export interface ModelFile {
  id: number;
  path: string;
  ext: string;
  created: number;
  deleted: number; // -1 alive
  events: [number, number, number][]; // [bucket, adds, dels]
  commits: number;
  churn: number;
  authors: { a: number; c: number }[];
}

export interface Model {
  buckets: number[];
  bucketDays: number;
  files: ModelFile[];
  authors: string[];
  activity: { commits: number; adds: number; dels: number }[];
  totalCommits: number;
}

export interface Insights {
  hotspots: { fileId: number; path: string; score: number; commits: number; churn: number }[];
  coupling: { a: number; b: number; pathA: string; pathB: string; support: number; confidence: number }[];
  busFactor: { fileId: number; path: string; author: string; share: number; commits: number }[];
  languages: { ext: string; files: number; churn: number }[];
}

export interface JobUpdate {
  id: string;
  status: "queued" | "cloning" | "parsing" | "mining" | "done" | "error";
  detail?: string;
  error?: string;
}

async function get<T>(path: string): Promise<T> {
  const res = await fetch(path);
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.json() as Promise<T>;
}

export const listRepos = () => get<RepoMeta[]>("/api/repos");
export const getMeta = (id: string) => get<RepoMeta>(`/api/repos/${id}/meta`);
export const getModel = (id: string) => get<Model>(`/api/repos/${id}/model`);
export const getInsights = (id: string) => get<Insights>(`/api/repos/${id}/insights`);

export async function analyze(url: string, force = false): Promise<{ id: string; cached: boolean }> {
  const res = await fetch("/api/analyze", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ url, force }),
  });
  const body = await res.json();
  if (!res.ok) throw new Error((body as { error?: string }).error ?? `HTTP ${res.status}`);
  return body as { id: string; cached: boolean };
}

export function watchJob(id: string, onUpdate: (u: JobUpdate) => void): () => void {
  const proto = location.protocol === "https:" ? "wss" : "ws";
  const ws = new WebSocket(`${proto}://${location.host}/ws/jobs/${id}`);
  ws.onmessage = (e) => onUpdate(JSON.parse(e.data as string) as JobUpdate);
  return () => ws.close();
}
