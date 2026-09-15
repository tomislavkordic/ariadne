import { describe, expect, it } from "vitest";
import {
  DEFAULT_UI_SCALE,
  UI_SCALES,
  parseUiScale,
  scaleCss,
  stepUiScale,
} from "./uiScale";

describe("uiScale", () => {
  it("parses only the scales the app offers, defaulting otherwise", () => {
    expect(parseUiScale("125")).toBe(125);
    expect(parseUiScale("100")).toBe(100);
    for (const bad of ["", "0", "1.25", "200", "abc", null, undefined])
      expect(parseUiScale(bad), String(bad)).toBe(DEFAULT_UI_SCALE);
  });

  it("steps through the list and clamps at both ends", () => {
    expect(stepUiScale(100, 1)).toBe(110);
    expect(stepUiScale(100, -1)).toBe(90);
    expect(stepUiScale(UI_SCALES[UI_SCALES.length - 1], 1)).toBe(150);
    expect(stepUiScale(UI_SCALES[0], -1)).toBe(75);
  });

  it("maps 100% to no zoom and plain viewport units", () => {
    expect(scaleCss(100)).toEqual({ zoom: "", vh: "1vh", vw: "1vw" });
  });

  it("divides the viewport units by the zoom, so 100 * var(--vh) still fills the window", () => {
    // zoom 1.25 draws every length 1.25x; 1vh / 1.25 drawn 1.25x is 1vh.
    expect(scaleCss(125)).toEqual({
      zoom: "1.25",
      vh: "calc(1vh / 1.25)",
      vw: "calc(1vw / 1.25)",
    });
    expect(scaleCss(80).zoom).toBe("0.8");
    expect(scaleCss(75)).toEqual({ zoom: "0.75", vh: "calc(1vh / 0.75)", vw: "calc(1vw / 0.75)" });
  });
});
