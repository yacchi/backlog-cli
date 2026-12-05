import { describe, it, expect } from "vitest";
import { createHash } from "node:crypto";
import { createSkillRegistry, skillRegistry } from "./registry.js";

const ALL = { scriptTools: true };
const NO_SCRIPT = { scriptTools: false };

function sha256(bytes: Buffer): string {
    return `sha256:${createHash("sha256").update(bytes).digest("hex")}`;
}

describe("skill registry — catalog", () => {
    it("lists the three skills, hiding backlog-analysis without script tools", () => {
        expect(skillRegistry.list(ALL).map((s) => s.uri)).toEqual([
            "skill://backlog-analysis/SKILL.md",
            "skill://backlog-content/SKILL.md",
            "skill://backlog-issues/SKILL.md",
        ]);
        expect(skillRegistry.list(NO_SCRIPT).map((s) => s.uri)).toEqual([
            "skill://backlog-content/SKILL.md",
            "skill://backlog-issues/SKILL.md",
        ]);
    });

    it("keeps each manifest URI name segment equal to the frontmatter name", () => {
        for (const skill of skillRegistry.list(ALL)) {
            const name = skill.uri.slice("skill://".length).split("/")[0];
            expect(skill.frontmatter.name).toBe(name);
        }
    });

    it("lists SKILL.md itself among the resources", () => {
        for (const skill of skillRegistry.list(ALL)) {
            expect(skill.resources.map((r) => r.uri)).toContain(skill.uri);
        }
    });
});

describe("skill registry — digests and sizes", () => {
    it("computes digest and size over the UTF-8 bytes of multibyte content", () => {
        const text = "日本語 🚀 ünïcödé\n";
        const registry = createSkillRegistry([
            {
                name: "demo",
                frontmatter: { name: "demo", description: "d" },
                files: { "SKILL.md": text },
            },
        ]);
        const [skill] = registry.list(ALL);
        const [resource] = skill.resources;
        const bytes = Buffer.from(text, "utf8");

        expect(resource.size).toBe(bytes.length);
        expect(resource.size).not.toBe(text.length);
        expect(resource.digest).toBe(sha256(bytes));
    });

    it("matches what resources/read serves for every resource of every skill", () => {
        for (const skill of skillRegistry.list(ALL)) {
            for (const resource of skill.resources) {
                const content = skillRegistry.read(resource.uri, ALL);
                expect(content).toBeDefined();
                const bytes = Buffer.from(content!.text, "utf8");
                expect(resource.size).toBe(bytes.length);
                expect(resource.digest).toBe(sha256(bytes));
            }
        }
    });
});

describe("skill registry — lookup", () => {
    it("returns undefined for a hidden skill's URIs without script tools", () => {
        const uri = "skill://backlog-analysis/SKILL.md";
        expect(skillRegistry.get(uri, NO_SCRIPT)).toBeUndefined();
        expect(skillRegistry.read(uri, NO_SCRIPT)).toBeUndefined();
        expect(skillRegistry.get(uri, ALL)).toBeDefined();
    });

    it("returns undefined for URIs that are not skills or do not exist", () => {
        expect(skillRegistry.get("skill://backlog-issues/missing.md", ALL)).toBeUndefined();
        expect(skillRegistry.get("skill://unknown/SKILL.md", ALL)).toBeUndefined();
        expect(skillRegistry.read("https://example.com/SKILL.md", ALL)).toBeUndefined();
        expect(skillRegistry.read("skill://backlog-issues/missing.md", ALL)).toBeUndefined();
    });

    it("serves every file of a skill with the mime type for its extension", () => {
        const registry = createSkillRegistry([
            {
                name: "demo",
                frontmatter: { name: "demo", description: "d" },
                files: { "SKILL.md": "# x", "tools/run.py": "print(1)", "notes.txt": "t" },
            },
        ]);
        expect(registry.read("skill://demo/tools/run.py", ALL)?.mimeType).toBe("text/x-python");
        expect(registry.read("skill://demo/notes.txt", ALL)?.mimeType).toBe("text/plain");
        expect(registry.read("skill://demo/SKILL.md", ALL)?.mimeType).toBe("text/markdown");
    });
});
