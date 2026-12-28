import { describe, expect, it } from "vitest";
import { applyCoat } from "./catCoat";
import { CAT_FRAME_PX, frameAt, mirrorPose } from "./catFrames";
import { gaitAt, WALK_STEPS } from "./catGait";

describe("studio sprite motion", () => {
  it("keeps one torso through the stride, alternating the two pairs of paws", () => {
    const { cell, delay } = frameAt("walk", 0, true, false);
    expect(cell).toBe(1);
    for (let step = 0; step < WALK_STEPS; step++) {
      expect(frameAt("walk", step * delay, true, false)).toMatchObject({
        cell,
        step,
      });
      const current = gaitAt(step);
      const opposite = gaitAt(step + WALK_STEPS / 2);
      expect(current.nearFore).toEqual(opposite.farFore);
      expect(current.nearHind).toEqual(opposite.farHind);
      expect(current.bob).toEqual(opposite.bob);
    }
    expect(frameAt("walk", WALK_STEPS * delay, true, false).step).toBe(0);
  });

  it("uses the current phase after a pause and stops ticking with reduced motion", () => {
    expect(frameAt("work", 305, true, false)).toMatchObject({
      cell: 6,
      delay: 255,
    });
    expect(frameAt("work", 305, false, false)).toMatchObject({
      cell: 5,
      delay: 315,
    });
    expect(frameAt("play", 10_000, true, false)).toMatchObject({
      cell: 13,
      delay: 240,
    });
    expect(frameAt("walk", 10_000, true, true)).toEqual({
      cell: 1,
      step: 0,
      delay: 0,
    });
  });

  it("keeps the seated calico facing the viewer in both seats", () => {
    expect(mirrorPose("calico", "work", true)).toBe(false);
    expect(mirrorPose("calico", "nap", true)).toBe(false);
    expect(mirrorPose("calico", "walk", true)).toBe(true);
    expect(mirrorPose("calico", "walk", false)).toBe(false);
    expect(mirrorPose("orange", "work", true)).toBe(true);
  });
});

function coatSample() {
  const width = CAT_FRAME_PX;
  const data = new Uint8ClampedArray(width * width * 4);
  const pixel = (x: number, y: number) => {
    const offset = 4 * (x + y * width);
    return data.subarray(offset, offset + 4);
  };
  const ctx = {
    canvas: { width, height: width },
    getImageData: () => ({ data }),
    putImageData: () => {},
  } as unknown as CanvasRenderingContext2D;
  return { ctx, pixel };
}

describe("studio coat continuity", () => {
  it("changes the dark olive stripes to amber only on non-desk ginger frames", () => {
    const { ctx, pixel } = coatSample();
    const stripe = pixel(50, 84);
    const sock = pixel(52, 126);
    stripe.set([84, 78, 20, 255]);
    sock.set([255, 252, 248, 255]);
    applyCoat(ctx, "orange", 5, false);
    applyCoat(ctx, "tabby", 1, false);
    expect([...stripe]).toEqual([84, 78, 20, 255]);
    applyCoat(ctx, "orange", 1, false);
    expect([...stripe]).toEqual([231, 108, 14, 255]);
    expect([...sock]).toEqual([255, 252, 248, 255]);
  });

  it("exchanges the calico patches on a turn without tinting eyes, ears or body", () => {
    const { ctx, pixel } = coatSample();
    const orange = [249, 152, 59, 255];
    const charcoal = [86, 72, 64, 255];
    const pink = [240, 153, 150, 255];
    pixel(96, 56).set(orange);
    pixel(118, 53).set(charcoal);
    pixel(103, 66).set(orange);
    pixel(91, 46).set(pink);
    pixel(58, 81).set(orange);
    applyCoat(ctx, "calico", 1, false);
    expect([...pixel(96, 56)]).toEqual(orange);
    applyCoat(ctx, "calico", 1, true);
    expect(pixel(96, 56)[0]).toBeLessThan(100);
    expect(pixel(118, 53)[0]).toBeGreaterThan(230);
    expect([...pixel(103, 66)]).toEqual(orange);
    expect([...pixel(91, 46)]).toEqual(pink);
    expect([...pixel(58, 81)]).toEqual(orange);
    pixel(85, 49).set(orange);
    applyCoat(ctx, "calico", 14, true);
    expect(pixel(85, 49)[0]).toBeLessThan(100);
  });
});
