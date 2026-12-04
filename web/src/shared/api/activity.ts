// Typed wrapper for GET /api/activity: the torrents loaded in the engine.

import { json } from "./client";

export type TransferState = "metadata" | "downloading" | "seeding" | "idle";

/** A torrent loaded in the engine, from GET /api/activity. */
export type Transfer = {
  infoHash: string;
  name: string;
  state: TransferState;
  downloadRate: number;
  uploadRate: number;
  peers: number;
  seeders: number;
  completed: number;
  size: number | null;
  streaming: boolean;
  itemIds: number[];
};

export const api = {
  activity: () => json<{ torrents: Transfer[] }>("/api/activity"),
};
