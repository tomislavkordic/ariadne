import { describe, expect, it } from "vitest";
import { popPlacement } from "./selectPlacement";

describe("popPlacement", () => {
  it("opens below when the list fits there", () => {
    const p = popPlacement(100, 130, 200, 720);
    expect(p.up).toBe(false);
    expect(p.maxHeight).toBe(200);
  });

  it("flips above when below is too small and above is roomier", () => {
    // Trigger near the bottom of a short window: 40px below, plenty above.
    const p = popPlacement(139, 165, 120, 205);
    expect(p.up).toBe(true);
    expect(p.maxHeight).toBe(120);
  });

  it("clamps the height to the chosen side instead of overflowing the viewport", () => {
    // Above is bigger than below but still smaller than the list: flip AND clamp.
    const p = popPlacement(150, 180, 400, 240);
    expect(p.up).toBe(true);
    expect(p.maxHeight).toBe(142); // above = 150 - 8

    // Neither side fits and below is the larger: stay down, clamp to below.
    const down = popPlacement(50, 80, 400, 240);
    expect(down.up).toBe(false);
    expect(down.maxHeight).toBe(152); // below = 240 - 80 - 8
  });

  it("measures against the scroll container's edges, not the window's", () => {
    // Window has 500px below the trigger, but the trigger sits 30px above the
    // bottom of the scrolling panel that clips the popover: below is 22px,
    // above (within the panel) is roomier → flip, clamped to the panel.
    const p = popPlacement(300, 330, 200, 900, { top: 100, bottom: 360 });
    expect(p.up).toBe(true);
    expect(p.maxHeight).toBe(192); // above = 300 - 100 - 8
    // A container larger than the window never widens the room.
    const w = popPlacement(300, 330, 200, 400, { top: -50, bottom: 2000 });
    expect(w.up).toBe(true); // below = 400-330-8 = 62 < 200, above = 292
    expect(w.maxHeight).toBe(200);
  });

  it("never returns a negative height", () => {
    const p = popPlacement(2, 4, 100, 6);
    expect(p.maxHeight).toBe(0);
  });
});
