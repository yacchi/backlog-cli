import { createHash } from "node:crypto";
import { GENERATED_SKILLS, type GeneratedSkill } from "./generated.js";

export const SKILL_URI_SCHEME = "skill://";
export const SKILL_MANIFEST_FILE = "SKILL.md";

/** Skills that only make sense when script tools are available. */
const SCRIPT_ONLY_SKILLS: ReadonlySet<string> = new Set(["backlog-analysis"]);

export interface SkillVisibility {
    /** Whether `backlog_query_script` / `backlog_mutate_script` are offered to this caller. */
    scriptTools: boolean;
}

export interface SkillResource {
    uri: string;
    digest: string;
    size: number;
}

export interface Skill {
    uri: string;
    frontmatter: Record<string, unknown>;
    resources: SkillResource[];
}

export interface SkillContent {
    uri: string;
    mimeType: string;
    text: string;
}

export interface SkillRegistry {
    /** Skills visible to the caller, with their manifest URI and every file as a resource. */
    list(visibility: SkillVisibility): Skill[];
    /** The skill whose SKILL.md is `uri`, if it is visible. */
    get(uri: string, visibility: SkillVisibility): Skill | undefined;
    /** Content of any file of a visible skill, if `uri` names one. */
    read(uri: string, visibility: SkillVisibility): SkillContent | undefined;
}

interface IndexedFile {
    uri: string;
    text: string;
    mimeType: string;
    digest: string;
    size: number;
}

interface IndexedSkill {
    name: string;
    scriptOnly: boolean;
    frontmatter: Record<string, unknown>;
    manifestUri: string;
    files: IndexedFile[];
}

/**
 * Builds a registry over `entries`. Digests and sizes are computed once here, over
 * the UTF-8 bytes that `read` returns, so the two can never disagree.
 */
export function createSkillRegistry(
    entries: readonly GeneratedSkill[],
    scriptOnlySkills: ReadonlySet<string> = SCRIPT_ONLY_SKILLS,
): SkillRegistry {
    const skills = new Map<string, IndexedSkill>();
    for (const entry of entries) {
        skills.set(entry.name, indexSkill(entry, scriptOnlySkills.has(entry.name)));
    }

    const isVisible = (skill: IndexedSkill, visibility: SkillVisibility): boolean =>
        !skill.scriptOnly || visibility.scriptTools;

    const toSkill = (skill: IndexedSkill): Skill => ({
        uri: skill.manifestUri,
        frontmatter: skill.frontmatter,
        resources: skill.files.map((file) => ({ uri: file.uri, digest: file.digest, size: file.size })),
    });

    return {
        list(visibility) {
            return [...skills.values()]
                .filter((skill) => isVisible(skill, visibility))
                .map(toSkill);
        },
        get(uri, visibility) {
            const skill = findSkill(skills, uri);
            if (!skill || !isVisible(skill, visibility) || uri !== skill.manifestUri) {
                return undefined;
            }
            return toSkill(skill);
        },
        read(uri, visibility) {
            const skill = findSkill(skills, uri);
            if (!skill || !isVisible(skill, visibility)) {
                return undefined;
            }
            const file = skill.files.find((f) => f.uri === uri);
            if (!file) {
                return undefined;
            }
            return { uri: file.uri, mimeType: file.mimeType, text: file.text };
        },
    };
}

/** Default registry over the committed generated skill table. */
export const skillRegistry: SkillRegistry = createSkillRegistry(GENERATED_SKILLS);

function indexSkill(entry: GeneratedSkill, scriptOnly: boolean): IndexedSkill {
    const files = Object.keys(entry.files).map((path): IndexedFile => {
        const text = entry.files[path];
        const bytes = Buffer.from(text, "utf8");
        return {
            uri: `${SKILL_URI_SCHEME}${entry.name}/${path}`,
            text,
            mimeType: mimeTypeFor(path),
            digest: `sha256:${createHash("sha256").update(bytes).digest("hex")}`,
            size: bytes.length,
        };
    });
    return {
        name: entry.name,
        scriptOnly,
        frontmatter: entry.frontmatter,
        manifestUri: `${SKILL_URI_SCHEME}${entry.name}/${SKILL_MANIFEST_FILE}`,
        files,
    };
}

/** Resolves the skill named by a `skill://<name>/<path>` URI, if any. */
function findSkill(skills: ReadonlyMap<string, IndexedSkill>, uri: string): IndexedSkill | undefined {
    if (!uri.startsWith(SKILL_URI_SCHEME)) {
        return undefined;
    }
    const rest = uri.slice(SKILL_URI_SCHEME.length);
    const slash = rest.indexOf("/");
    if (slash <= 0) {
        return undefined;
    }
    return skills.get(rest.slice(0, slash));
}

function mimeTypeFor(path: string): string {
    if (path.endsWith(".md")) {
        return "text/markdown";
    }
    if (path.endsWith(".py")) {
        return "text/x-python";
    }
    return "text/plain";
}
