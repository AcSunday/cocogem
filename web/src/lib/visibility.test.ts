import { describe, expect, it } from "vitest";
import {
  GOD_PERSPECTIVE,
  audienceBadge,
  parsePerspectiveKey,
  perspectiveKey,
  visibleInPerspective,
} from "./visibility";

describe("visibility projection and badges", () => {
  const members = [
    { id: "cat-a", display_name: "猫猫A", handle: "cata" },
    { id: "cat-b", display_name: "猫猫B", handle: "catb" },
    { id: "ref", display_name: "裁判", handle: "referee" },
  ];

  const pubMsg = {};
  const privMsg = { audience: "private", visible_to: ["cat-a", "ref"] };
  const blindSealed = {
    audience: "blind",
    visible_to: ["cat-a"],
    blind_batch_id: "blind:1:root",
  };
  const blindUnsealed = {
    ...blindSealed,
    unsealed_at: "2026-12-09T06:00:00Z",
  };

  it("shows everything in God perspective", () => {
    for (const item of [pubMsg, privMsg, blindSealed, blindUnsealed]) {
      expect(visibleInPerspective(item, GOD_PERSPECTIVE)).toBe(true);
    }
  });

  it("shows only public and unsealed blind in public perspective", () => {
    const pub = { kind: "public" as const };
    expect(visibleInPerspective(pubMsg, pub)).toBe(true);
    expect(visibleInPerspective(blindUnsealed, pub)).toBe(true);
    expect(visibleInPerspective(privMsg, pub)).toBe(false);
    expect(visibleInPerspective(blindSealed, pub)).toBe(false);
  });

  it("enforces member whitelist in member perspective", () => {
    const asA = { kind: "member" as const, memberId: "cat-a" };
    const asB = { kind: "member" as const, memberId: "cat-b" };
    expect(visibleInPerspective(privMsg, asA)).toBe(true);
    expect(visibleInPerspective(privMsg, asB)).toBe(false);
    expect(visibleInPerspective(blindSealed, asA)).toBe(true);
    expect(visibleInPerspective(blindSealed, asB)).toBe(false);
    expect(visibleInPerspective(blindUnsealed, asB)).toBe(true);
    expect(visibleInPerspective({ audience: "unknown_future" }, asA)).toBe(false);
  });

  it("builds corner badges only for non-public records", () => {
    expect(audienceBadge(pubMsg, members)).toBeUndefined();
    const privBadge = audienceBadge(privMsg, members);
    expect(privBadge?.kind).toBe("private");
    expect(privBadge?.label).toContain("猫猫A");
    expect(privBadge?.label).toContain("裁判");

    const sealedBadge = audienceBadge(blindSealed, members);
    expect(sealedBadge?.kind).toBe("blind_sealed");
    expect(sealedBadge?.label).toContain("盲研暂封中");

    const unsealedBadge = audienceBadge(blindUnsealed, members);
    expect(unsealedBadge?.kind).toBe("blind_unsealed");
    expect(unsealedBadge?.label).toContain("盲研已解封");
  });

  it("round-trips perspective keys cleanly", () => {
    expect(parsePerspectiveKey(perspectiveKey(GOD_PERSPECTIVE))).toEqual(GOD_PERSPECTIVE);
    expect(parsePerspectiveKey(perspectiveKey({ kind: "public" }))).toEqual({ kind: "public" });
    expect(
      parsePerspectiveKey(perspectiveKey({ kind: "member", memberId: "cat-a" })),
    ).toEqual({ kind: "member", memberId: "cat-a" });
  });
});
