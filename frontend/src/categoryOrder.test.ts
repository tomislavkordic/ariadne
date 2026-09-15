import { describe, expect, it } from "vitest";
import { orderCategories } from "./categoryOrder";

describe("orderCategories", () => {
  it("orders known categories by the canonical CATEGORY_ORDER", () => {
    expect(
      orderCategories(["Risk & quality", "Start here", "Architecture"]),
    ).toEqual(["Start here", "Architecture", "Risk & quality"]);
  });

  it("appends unknown categories alphabetically, after the known ones", () => {
    expect(orderCategories(["Zebra", "Architecture", "Alpha"])).toEqual([
      "Architecture",
      "Alpha",
      "Zebra",
    ]);
  });

  it('always puts "Other" last', () => {
    expect(orderCategories(["Other", "Concepts", "Zed"])).toEqual([
      "Concepts",
      "Zed",
      "Other",
    ]);
  });

  it("returns only the categories present, deduped", () => {
    expect(orderCategories(["Concepts", "Concepts"])).toEqual(["Concepts"]);
  });
});
