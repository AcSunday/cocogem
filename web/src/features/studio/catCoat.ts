import type { CatBreedId } from "../../lib/cats";

// The calico's ginger patch is over her anatomical right eye. The artwork
// looks right by default. Turning must exchange the two pigments without
// recolouring the eyes, inner ears, white blaze or the rest of the coat.
type Face = {
  left: number;
  top: number;
  split: number;
  bottom: number;
  eyes: readonly [number, number, number, number];
  closed?: boolean;
};
const sideFaces: Partial<Record<number, Face>> = {
  1: { left: 75, top: 30, split: 111, bottom: 76, eyes: [103, 66, 122, 65] },
  4: { left: 69, top: 11, split: 103, bottom: 51, eyes: [97, 43, 114, 41] },
  9: { left: 55, top: 8, split: 90, bottom: 57, eyes: [82, 46, 102, 42] },
  12: { left: 62, top: 32, split: 101, bottom: 81, eyes: [90, 70, 110, 68] },
  13: { left: 62, top: 32, split: 101, bottom: 81, eyes: [90, 70, 110, 68] },
  14: {
    left: 54,
    top: 12,
    split: 92,
    bottom: 65,
    eyes: [85, 49, 107, 46],
    closed: true,
  },
};

function calico(data: Uint8ClampedArray, width: number, face: Face) {
  const [nearX, nearY, farX, farY] = face.eyes;
  for (let y = face.top; y < face.bottom; y++) {
    for (let x = face.left; x < width; x++) {
      const i = (y * width + x) * 4;
      const r = data[i],
        g = data[i + 1],
        b = data[i + 2];
      if (data[i + 3] < 170 || r < 42 || b > 134) continue;
      if (
        !face.closed &&
        ((x - nearX) ** 2 + (y - nearY) ** 2 < 38 ||
          (x - farX) ** 2 + (y - farY) ** 2 < 29)
      )
        continue;
      const split = face.split + (y - nearY) * 0.24;
      if (x <= split && r - g > 30 && g - b > 18) {
        data[i] = r * 0.34;
        data[i + 1] = g * 0.46;
        data[i + 2] = g * 0.42;
      } else if (x > split && r < 148 && r - g < 32 && g - b < 28) {
        data[i] = 2.7 * r + 19;
        data[i + 1] = g * 1.95 + 12;
        data[i + 2] = b * 0.83 + 4;
      }
    }
  }
}

// Non-desk cells in the ginger sheet use a separate olive ink for stripes.
// Keep the line art, eyes, collar, white paws and fur highlights intact.
function ginger(data: Uint8ClampedArray) {
  for (let i = 0; i < data.length; i += 4) {
    const r = data[i],
      g = data[i + 1],
      b = data[i + 2];
    if (r < 32 || r > 180 || r - g > 16 || r < g || g - b < 6) continue;
    data[i] = r * 1.5 + 105;
    data[i + 1] = g * 1.19 + 15;
    data[i + 2] = b * 0.48 + 4;
  }
}

export function applyCoat(
  ctx: CanvasRenderingContext2D,
  breed: CatBreedId,
  cell: number,
  mirrored: boolean,
) {
  const face = breed === "calico" && mirrored && sideFaces[cell];
  const orange = breed === "orange" && cell !== 5 && cell !== 6;
  if (!face && !orange) return;
  const { width, height } = ctx.canvas;
  const image = ctx.getImageData(0, 0, width, height);
  if (face) calico(image.data, width, face);
  else ginger(image.data);
  ctx.putImageData(image, 0, 0);
}
