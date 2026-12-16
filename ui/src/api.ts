// API types for the Forgejo plugin's backend routes.
// The paths are relative to the plugin's own mount: the console's api client
// is already bound to /api/v1/plugins/forgejo/api.

import type { HttpClient } from "@ainsel/plugin-sdk";

// The console's HTTP client rejects with an Error that also carries the HTTP
// `status` and, when the response body parsed as JSON, that body.
// A catch parameter is `unknown` in strict TypeScript, so every handler that
// reads one of these goes through this accessor instead of annotating the
// parameter `any` — the shape the client actually answers, in one place.
export interface ApiError {
  status?: number;
  body?: Record<string, unknown>;
  message?: string;
}

// Reads a thrown value as the shape above. Never throws: a value that is not
// an Error still answers, with only the fields it happens to carry.
export function asApiError(err: unknown): ApiError {
  return (err ?? {}) as ApiError;
}

// Subject is an issue or pull request.
export interface Subject {
  repo: string;
  number: number;
  kind: string; // "issues" or "pulls"
  title?: string;
  branch?: string;
  body?: string;
}

// Run is one AInsel run.
export interface Run {
  id: string;
  // agent is the hub's id for the agent; agentName the display name the plugin
  // resolved for it (the id again when the hub would not name it) — what a page shows.
  agent: string;
  agentName?: string;
  role: string;
  status: string;
  connector: string;
  start: string; // ISO8601
  end?: string; // ISO8601
  durationMs?: number;
  costUsd?: number | null;
  costKnown: boolean;
  subject: Subject;
  url: string;
  issueUrl?: string;
}

// Item is an issue or pull request the agents worked on.
export interface Item {
  subject: Subject;
  url: string;
  runs: Run[];
  durationMs: number;
  costUsd?: number | null;
  costKnown: boolean;
  lastActivity: string; // ISO8601
  prs: Item[];
}

// Repo is a repository's work.
export interface Repo {
  repo: string;
  url: string;
  items: Item[];
  costUsd?: number | null;
  costKnown: boolean;
}

// WorkResponse is what /api/work returns. `reason` is the empty-answer
// explanation: present exactly when the answer is empty because no AInsel
// groups are observed yet, so a page can say why it is empty.
export interface WorkResponse {
  repos: Repo[];
  reason?: string;
}

// NowResponse is what /api/now returns. `reason` carries the same explanation
// as WorkResponse's.
export interface NowResponse {
  runs: Run[];
  reason?: string;
}

// ItemResponse is what /api/work/{owner}/{repo}/{number} returns.
export interface ItemResponse {
  item: Item;
}

// InvocationResponse is what /api/invocations/{id}/work returns.
export interface InvocationResponse {
  item: Item;
  siblingsCostUsd?: number | null;
  siblingsCostKnown: boolean;
}

// -- the observed groups ---------------------------------------------------------

// ObserveResponse is the GET answer: the observed group names, never null. An
// empty list is the honest "nothing is observed yet".
export interface ObserveResponse {
  groups: string[];
}

// PutObserveResponse is the PUT answer: the stored names, plus a warning for
// each group in which the caller's agent list shows no agent — a typo, or a
// group not created yet. Every name is stored as given; the warnings are the
// "check this" half of the answer, not a refusal.
export interface PutObserveResponse {
  groups: string[];
  warnings: string[];
}

// getObserve reads the observed groups. It is a read of the plugin's own store
// and asks for anything else, so it answers for any caller.
export function getObserve(api: HttpClient): Promise<ObserveResponse> {
  return api.get<ObserveResponse>("/observe");
}

// putObserve replaces the whole observed list. It is admin-only — a refusal
// carries the HTTP `status` and the message on the error. On success the answer
// is the stored list and the warnings about any group with no visible agent.
export function putObserve(api: HttpClient, groups: string[]): Promise<PutObserveResponse> {
  return api.put<PutObserveResponse>("/observe", { groups });
}

// WorkApi is the slice of the SDK's HttpClient the UI uses for work endpoints.
export interface WorkApi {
  get(
    path: string,
    init?: { query?: Record<string, string> },
  ): Promise<WorkResponse | NowResponse | ItemResponse | InvocationResponse>;
}
