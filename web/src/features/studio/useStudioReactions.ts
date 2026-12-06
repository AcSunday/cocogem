import { useCallback, useEffect, useRef, useState } from "react";

export interface PetReaction {
  readonly id: number;
  readonly text: string;
  readonly combo: boolean;
  readonly kind: "pet" | "action";
}

const PET_EMOTES = {
  zh: ["♥ 喵~", "♪ 呼噜~", "♥ 蹭蹭", "✨ 开心"],
  en: ["♥ meow~", "♪ purr~", "♥ nuzzle", "✨ happy"],
} as const;

const COMBO_EMOTES = {
  zh: "♥♥ 超开心~",
  en: "♥♥ purr overdrive!",
} as const;

const PET_COMBO_WINDOW_MS = 2500;
const PET_COMBO_THRESHOLD = 3;
const PET_REACTION_MS = 1150;
const PET_COMBO_REACTION_MS = 1450;
const ACTION_REACTION_MS = 1300;

function without<T>(record: Record<string, T>, key: string) {
  const copy = { ...record };
  delete copy[key];
  return copy;
}

export function useStudioReactions(lang: string) {
  const [reactions, setReactions] = useState<Record<string, PetReaction>>({});
  const reactionSeq = useRef(1);
  const petHistory = useRef<Record<string, number[]>>({});
  const reactionTimers = useRef<Record<string, number>>({});

  const clearTimers = useCallback(() => {
    for (const id of Object.values(reactionTimers.current)) {
      window.clearTimeout(id);
    }
    reactionTimers.current = {};
  }, []);

  useEffect(() => clearTimers, [clearTimers]);

  const scheduleClearReaction = useCallback(
    (agentID: string, seq: number, delayMs: number) => {
      window.clearTimeout(reactionTimers.current[agentID]);
      reactionTimers.current[agentID] = window.setTimeout(() => {
        delete reactionTimers.current[agentID];
        setReactions((cur) =>
          cur[agentID]?.id === seq ? without(cur, agentID) : cur,
        );
      }, delayMs);
    },
    [],
  );

  const petAgent = useCallback(
    (agentID: string) => {
      const now = Date.now();
      const recent = (petHistory.current[agentID] ?? []).filter(
        (stamp) => now - stamp <= PET_COMBO_WINDOW_MS,
      );
      recent.push(now);
      petHistory.current[agentID] = recent;

      const combo = recent.length >= PET_COMBO_THRESHOLD;
      const seq = reactionSeq.current++;
      const locale = lang === "en" ? "en" : "zh";
      const pool = PET_EMOTES[locale];
      const text = combo ? COMBO_EMOTES[locale] : pool[seq % pool.length];
      setReactions((cur) => ({
        ...cur,
        [agentID]: { id: seq, text, combo, kind: "pet" },
      }));
      scheduleClearReaction(
        agentID,
        seq,
        combo ? PET_COMBO_REACTION_MS : PET_REACTION_MS,
      );
    },
    [lang, scheduleClearReaction],
  );

  const showActionEmote = useCallback(
    (agentID: string, text: string) => {
      const seq = reactionSeq.current++;
      setReactions((cur) => ({
        ...cur,
        [agentID]: { id: seq, text, combo: false, kind: "action" },
      }));
      scheduleClearReaction(agentID, seq, ACTION_REACTION_MS);
    },
    [scheduleClearReaction],
  );

  const resetReactions = useCallback(() => {
    clearTimers();
    petHistory.current = {};
    setReactions({});
  }, [clearTimers]);

  return { reactions, petAgent, showActionEmote, resetReactions };
}
