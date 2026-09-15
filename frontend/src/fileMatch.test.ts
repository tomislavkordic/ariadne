import { describe, expect, it } from "vitest";
import { indexFiles, matchFiles, matchIndexed } from "./fileMatch";

describe("matchFiles", () => {
  // The case that motivated the ranking, observed live: a plain substring
  // filter put a license file whose DIRECTORY matched above the source file
  // the query named — and the top match is what Enter runs, paid.
  it("ranks a basename match above a directory-only match", () => {
    const got = matchFiles(
      ["cmd/toml-test-decoder/COPYING", "decode.go", "encode.go"],
      "decode",
    );
    expect(got).toEqual(["decode.go", "cmd/toml-test-decoder/COPYING"]);
  });

  it("ranks basename-starts-with above basename-contains", () => {
    const got = matchFiles(["internal/predecode.go", "decode.go"], "decode");
    expect(got).toEqual(["decode.go", "internal/predecode.go"]);
  });

  it("keeps original order within a tier and matches case-insensitively", () => {
    const got = matchFiles(["b/Decode.go", "a/decode_test.go"], "DEC");
    expect(got).toEqual(["b/Decode.go", "a/decode_test.go"]);
  });

  it("returns everything unranked for an empty query, nothing for a miss", () => {
    const files = ["a.go", "b.go"];
    expect(matchFiles(files, "  ")).toEqual(files);
    expect(matchFiles(files, "zzz")).toEqual([]);
  });

  it("matches identically over a prepared index (the picker indexes once per load)", () => {
    const files = ["cmd/toml-test-decoder/COPYING", "decode.go", "internal/predecode.go", "b/Decode.go"];
    const index = indexFiles(files);
    for (const q of ["decode", "DEC", "cmd", "", "zzz"]) {
      expect(matchIndexed(index, q)).toEqual(matchFiles(files, q));
    }
  });
});
