import { expect, it } from "vitest";
import { CAT_PRESETS, resolveStudioCat } from "./cats";

it("defines Meiqiu metadata on the ragdoll preset", () => {
  expect(CAT_PRESETS[0]).toEqual({
    id: "ragdoll",
    value: "cat:ragdoll",
    zhName: "煤球",
    enName: "Meiqiu",
    zhTag: "海豹手套布偶",
    enTag: "Seal Mitted",
    bg: "#1d2738",
  });
});

it("resolves Meiqiu and legacy ragdoll hints to the ragdoll preset", () => {
  expect(resolveStudioCat("cat:ragdoll")).toBe(CAT_PRESETS[0]);
  expect(resolveStudioCat(undefined, "煤球")).toBe(CAT_PRESETS[0]);
  expect(resolveStudioCat(undefined, "Meiqiu")).toBe(CAT_PRESETS[0]);
  expect(resolveStudioCat(undefined, "meiqiu")).toBe(CAT_PRESETS[0]);
  expect(resolveStudioCat(undefined, "ragdoll")).toBe(CAT_PRESETS[0]);
  expect(resolveStudioCat(undefined, "布偶猫")).toBe(CAT_PRESETS[0]);
});
