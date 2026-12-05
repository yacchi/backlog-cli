import { describe, it, expect, beforeAll, afterAll } from "vitest";
import { mkdtemp, mkdir, writeFile, rm, readFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { renderGenerated, GENERATED_FILE } from "../../scripts/gen-skills";

const VALID_SKILL = [
    "---",
    "name: demo",
    "description: A demo skill",
    "metadata:",
    "  version: \"1\"",
    "---",
    "",
    "Body",
    "",
].join("\n");

describe("generated skill table", () => {
    it("matches a fresh render of the skill sources", async () => {
        const committed = await readFile(GENERATED_FILE, "utf8");
        expect(committed).toBe(renderGenerated());
    });
});

describe("skill generator", () => {
    let root: string;
    let skillsDir: string;
    let includesFile: string;

    beforeAll(async () => {
        root = await mkdtemp(join(tmpdir(), "gen-skills-"));
        skillsDir = join(root, "skills");
        includesFile = join(skillsDir, "includes.json");
    });

    afterAll(async () => {
        await rm(root, { recursive: true, force: true });
    });

    async function setSkill(dirName: string, content: string) {
        await mkdir(join(skillsDir, dirName), { recursive: true });
        await writeFile(join(skillsDir, dirName, "SKILL.md"), content);
        await writeFile(includesFile, "{}");
    }

    function render() {
        return renderGenerated({ skillsDir, includesFile, repoRoot: root });
    }

    it("rejects a frontmatter name that differs from the directory name", async () => {
        await setSkill("demo", VALID_SKILL.replace("name: demo", "name: other"));
        expect(() => render()).toThrow(/must equal directory name/);
    });

    it("rejects unsupported YAML in the frontmatter", async () => {
        await setSkill("demo", VALID_SKILL.replace("description: A demo skill", "description: [a, b]"));
        expect(() => render()).toThrow(/unsupported YAML/);
    });

    it("rejects a missing description", async () => {
        await setSkill("demo", VALID_SKILL.replace("description: A demo skill\n", ""));
        expect(() => render()).toThrow(/"description" is required/);
    });

    it("includes files pulled in through includes.json", async () => {
        await setSkill("demo", VALID_SKILL);
        await writeFile(join(root, "shared.md"), "shared text");
        await writeFile(includesFile, JSON.stringify({ demo: { "references/shared.md": "shared.md" } }));
        expect(render()).toContain("\"references/shared.md\": \"shared text\"");
    });

    it("accepts a quoted description and a nested metadata map", async () => {
        await setSkill("demo", VALID_SKILL.replace("description: A demo skill", "description: \"Quoted\""));
        const out = render();
        expect(out).toContain("description: \"Quoted\"");
        expect(out).toContain("version: \"1\"");
    });
});
