import type { TLRecord, TLStoreSnapshot } from "tldraw";

type DrawingMessage =
  | {
      type: "snapshot";
      snapshot: TLStoreSnapshot;
    }
  | {
      type: "changes";
      added: TLRecord[];
      updated: TLRecord[];
      removed: string[];
    }
  | {
      type: "reset";
    };

export type ServerMessage = DrawingMessage;