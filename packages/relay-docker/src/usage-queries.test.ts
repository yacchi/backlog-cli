import { describe, it, expect } from "vitest";
import { USAGE_QUERIES, USAGE_QUERY_NAMES } from "./usage-queries";

describe("USAGE_QUERIES", () => {
    it("has the same keys in the same order as USAGE_QUERY_NAMES", () => {
        expect(Object.keys(USAGE_QUERIES)).toEqual([...USAGE_QUERY_NAMES]);
    });

    it("sets limit to the number of the last limit command", () => {
        for (const name of USAGE_QUERY_NAMES) {
            const spec = USAGE_QUERIES[name];
            const lastCommand = spec.queryString.split("\n| ").at(-1) ?? "";
            const match = /^limit (\d+)$/.exec(lastCommand);
            expect(match, `${name} must end with a limit command`).not.toBeNull();
            expect(spec.limit).toBe(Number(match?.[1]));
        }
    });

    it("starts every query with the tool component filter", () => {
        for (const name of USAGE_QUERY_NAMES) {
            expect(USAGE_QUERIES[name].queryString.startsWith("filter component = \"tool\"")).toBe(true);
        }
    });

    it("joins commands with newline-pipe and contains no interpolation", () => {
        for (const name of USAGE_QUERY_NAMES) {
            const { queryString } = USAGE_QUERIES[name];
            expect(queryString).not.toContain("${");
            expect(queryString).not.toMatch(/\n(?!\| )/);
        }
    });
});
