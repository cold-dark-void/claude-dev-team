/**
 * DeepSeek Harness (DSH) host adapter for the dev-team plugin.
 *
 * The plugin's Markdown is written for Claude Code. DSH reads the same
 * Markdown, so this adapter ships it to DSH's three native surfaces instead of
 * translating it:
 *
 * - `skills/`   → a `ctx.skills` provider named `dev-team` over the packaged
 *   skill tree, with the host preamble prepended to every loaded body.
 * - `commands/` → `ctx.commands` slash commands; each handler injects the
 *   command brief plus the user's arguments as one user message.
 * - `agents/`   → runtime skills named `dev-team-<role>` that any DSH
 *   subagent can load as a role brief.
 *
 * The adapter imports `node:` builtins only. That is a hard requirement, not a
 * preference: DSH installs a local path as a symlink into the profile, so a
 * bare `@deepseek-ai/…` import resolves from this repo, where no DSH packages
 * are installed, and the plugin row fails to load. The skill shapes, the
 * message shape, and the invocation grammar below mirror the host contracts.
 *
 * The adapter is read-only: it never rewrites a plugin file, and it keeps the
 * split between `commands/` and `skills/` exactly as the repo defines it.
 *
 * @module claude-dev-team/dsh
 */
import { randomUUID } from "node:crypto";
import { existsSync, readFileSync, readdirSync } from "node:fs";
import { basename, dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

/** Plugin name; the patch row that mounts this adapter is `dev-team`. */
export const name = "dev-team";

/** The host services this adapter contributes to. */
export const inject = ["skills", "commands"];

const moduleDir = dirname(fileURLToPath(import.meta.url));

/** Absolute root of the installed plugin (the repo root in a path install). */
const packageRoot = dirname(moduleDir);

const skillsRoot = join(packageRoot, "skills");
const commandsRoot = join(packageRoot, "commands");
const agentsRoot = join(packageRoot, "agents");

/** Skill-provider name; unique in the layer, kebab-case. */
const PROVIDER = "dev-team";

/**
 * Standard precedence rank for packaged providers (`BUNDLED_SKILL_RANK`).
 * Lower ranks win a duplicate name, so project- and user-owned skills keep
 * priority over the packaged ones.
 */
const BUNDLED_RANK = 600;

/** Skill-name grammar, mirroring `@deepseek-ai/dsh-skill`. */
const SKILL_NAME = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;

/** Command-name grammar, mirroring `@deepseek-ai/dsh-commands`. */
const COMMAND_NAME = /^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$/;

/** Leading YAML frontmatter block of a plugin Markdown file. */
const FRONTMATTER = /^---[ \t]*\r?\n([\s\S]*?)\r?\n---[ \t]*\r?\n?/;

/** A frontmatter key with a scalar, a folded (`>`) or a literal (`|`) value. */
const FRONTMATTER_KEY = /^([A-Za-z0-9_-]+):[ \t]*(.*)$/;

/** Block-scalar header: `>`, `|`, with optional chomping and indent indicators. */
const BLOCK_SCALAR = /^[|>][+-]?[0-9]*$/;

/** Values DSH's skill provider accepts as booleans. */
const TRUTHY = new Set(["1", "true", "yes", "on"]);
const FALSY = new Set(["0", "false", "no", "off"]);

/**
 * The Claude Code → DSH translation, prepended to every skill body and command
 * brief this adapter serves. Compact on purpose: it rides along with each
 * loaded surface.
 */
const HOST_PREAMBLE = [
	`<dev-team-host host="dsh" pluginRoot="${packageRoot}">`,
	"The dev-team brief below was written for Claude Code. This block is the host translation; apply it wherever the brief and this block differ.",
	`- Plugin paths: \`skills/…\`, \`commands/…\`, \`agents/…\`, \`tools/…\`, \`docs/…\` in the brief are plugin-root-relative. Read them at ${packageRoot}/skills/…`,
	`- Plugin scripts: run them from the project working directory with the plugin root exported — \`CLAUDE_PLUGIN_ROOT=${packageRoot} bash ${packageRoot}/skills/<skill>/<script>.sh <args>\`. Exporting it satisfies \`skills/plugin-dir.sh\` tier 0, so nested scripts resolve too. Never \`cd\` into the plugin root: plugin state belongs under the project's \`$MROOT/.claude/…\`, and \`$CLAUDE_PLUGIN_ROOT\` is not exported into DSH shells for you.`,
	"- Host tools: `TaskCreate`/`TaskList`/`TaskUpdate`/`TaskGet` → `team_task_create`/`team_task_list`/`team_task_update`/`team_task_get`; `SendMessage` → `send_message`; `AskUserQuestion` → `ask_user_question`; `CronCreate` → `schedule_create`; `Task(...)`/`subagent_type` spawns → the `subagent` tool, with the matching `dev-team-<role>` skill as the child's role brief. `spawn_teammate` + `send_message` for durable, addressable teammates.",
	"- Model tiers `opus`/`sonnet`/`haiku` are Claude names. Pass a DSH model id, omit the model and inherit the session default, or read the DSH column of `skills/model-map`.",
	"- A capability the host lacks: print the would-be action and continue, or halt per the gate's fail mode. Never fabricate tool output (`docs/host-tool-map.md`).",
	"</dev-team-host>",
].join("\n");

/**
 * Header for a served role brief: DSH has no per-spawn persona field, so the
 * brief is content the caller pastes into the child, not spawn config.
 * @param role - the `agents/<role>.md` agent name.
 * @param model - the frontmatter `model` tier, kept for reference only.
 * @returns The preamble text.
 */
function rolePreamble(role, model) {
	return [
		`<dev-team-role name="${role}" host="dsh"${model === "" ? "" : ` claudeModelTier="${model}"`}>`,
		`This is the dev-team \`${role}\` role brief. DSH has no per-spawn persona field: load this brief to play the role, and paste it into the prompt of the \`subagent\` (or \`spawn_teammate\`) you are running it in.`,
		"The `claudeModelTier` attribute is a Claude Code name, not a DSH model id; it is informational. Dev-team memory paths in the brief resolve through `CLAUDE_PLUGIN_ROOT=" + packageRoot + "` and the project's `$MROOT/.claude/…`.",
		"</dev-team-role>",
	].join("\n");
}

/**
 * Read one value out of a frontmatter value list, tolerating the block-scalar
 * form (`description: >` followed by indented lines).
 * @param lines - the frontmatter block's lines.
 * @returns The parsed fields, lower-cased by key, and the Markdown body.
 */
function parseFrontmatter(text) {
	const match = FRONTMATTER.exec(text);
	const fields = new Map();
	if (match === null) return { fields, body: text.trim() };
	const lines = match[1].split(/\r?\n/);
	for (let index = 0; index < lines.length; index += 1) {
		const pair = FRONTMATTER_KEY.exec(lines[index]);
		if (pair === null) continue;
		const key = pair[1].toLowerCase();
		let value = pair[2].trim();
		if (BLOCK_SCALAR.test(value)) {
			const block = [];
			while (index + 1 < lines.length && (/^[ \t]+\S/.test(lines[index + 1]) || lines[index + 1].trim() === "")) {
				index += 1;
				block.push(lines[index].replace(/^[ \t]+/, ""));
			}
			while (block.length > 0 && block.at(-1).trim() === "") block.pop();
			value = value.startsWith(">") ? block.join(" ").trim() : block.join("\n").trim();
		}
		fields.set(key, value.replace(/^["']|["']$/g, ""));
	}
	return { fields, body: text.slice(match[0].length).trim() };
}

/**
 * Read a plugin Markdown file.
 * @param file - absolute path to a `.md` file.
 * @returns The frontmatter fields and the Markdown body.
 */
function readMarkdown(file) {
	return parseFrontmatter(readFileSync(file, "utf8"));
}

/**
 * Sorted Markdown files directly inside a directory. Directories are not
 * walked: `commands/` and `agents/` are flat by repo convention.
 * @param dir - absolute directory path.
 * @returns Absolute paths, sorted by file name.
 */
function markdownFiles(dir) {
	if (existsSync(dir) === false) return [];
	return readdirSync(dir, { withFileTypes: true })
		.filter((entry) => entry.isFile() && entry.name.endsWith(".md"))
		.map((entry) => join(dir, entry.name))
		.sort((left, right) => (left < right ? -1 : 1));
}

/**
 * Resolve a frontmatter boolean the way the host's skill provider does.
 * @param value - the raw frontmatter value, if any.
 * @param fallback - the default when the key is absent or unreadable.
 * @returns The resolved boolean.
 */
function toBoolean(value, fallback) {
	if (value === void 0) return fallback;
	const text = value.trim().toLowerCase();
	if (TRUTHY.has(text)) return true;
	if (FALSY.has(text)) return false;
	return fallback;
}

/**
 * One packaged skill: `skills/<name>/SKILL.md`, or a loose `skills/<name>.md`.
 * @param file - absolute path to the skill's Markdown entry point.
 * @param dir - the skill's resource directory.
 * @returns A skill candidate, or `undefined` when the entry is not a skill.
 */
function skillCandidate(file, dir) {
	let document;
	try {
		document = readMarkdown(file);
	} catch {
		return void 0;
	}
	const name = document.fields.get("name");
	const description = document.fields.get("description");
	if (name === void 0 || SKILL_NAME.test(name) === false) return void 0;
	if (description === void 0 || description === "") return void 0;
	return {
		name,
		description,
		...document.fields.get("whentouse") === void 0 ? {} : { whenToUse: document.fields.get("whentouse") },
		invocation: {
			modelInvocable: toBoolean(document.fields.get("disable-model-invocation"), false) === false,
			userInvocable: toBoolean(document.fields.get("user-invocable"), true),
		},
		source: "bundled",
		provider: PROVIDER,
		path: file,
		resourceBase: { kind: "directory", path: dir },
		rank: BUNDLED_RANK,
		locator: file,
	};
}

/**
 * Discover the packaged skills. Mirrors the host filesystem provider's layout:
 * a directory counts only when it holds `SKILL.md`, and `.system` is skipped.
 * @returns The packaged skill candidates, sorted by name.
 */
function discoverSkills() {
	if (existsSync(skillsRoot) === false) return [];
	const found = [];
	for (const entry of readdirSync(skillsRoot, { withFileTypes: true })) {
		if (entry.name === ".system") continue;
		if (entry.isDirectory()) {
			const bundle = join(skillsRoot, entry.name, "SKILL.md");
			const candidate = existsSync(bundle) ? skillCandidate(bundle, join(skillsRoot, entry.name)) : void 0;
			if (candidate !== void 0) found.push(candidate);
			continue;
		}
		if (entry.isFile() && entry.name.endsWith(".md")) {
			const candidate = skillCandidate(join(skillsRoot, entry.name), skillsRoot);
			if (candidate !== void 0) found.push(candidate);
		}
	}
	return found.sort((left, right) => (left.name < right.name ? -1 : 1));
}

/**
 * Render one command invocation as the model-visible prompt text.
 * @param command - command name, without the slash.
 * @param args - the user's trimmed input after the command name.
 * @param body - the command brief, frontmatter removed.
 * @returns The text injected as a user message.
 */
function commandText(command, args, body) {
	return [
		HOST_PREAMBLE,
		"",
		`<dev-team-command name="/${command}">`,
		body,
		"</dev-team-command>",
		"",
		args === "" ? "User arguments: (none supplied)" : `User arguments: ${args}`,
		"",
		`Run the /${command} brief above against the current project. \`$ARGUMENTS\` in the brief refers to the user arguments line.`,
	].join("\n");
}

/**
 * Build one user-role message, in the shape `@deepseek-ai/dsh-llm` defines
 * (`{ id, role, content, source }`, frozen): the message a human typed, with
 * the command brief attached.
 * @param text - the complete message text.
 * @returns The frozen message for `agent.followup`.
 */
function userMessage(text) {
	return Object.freeze({
		id: randomUUID(),
		role: "user",
		content: Object.freeze([Object.freeze({ type: "text", text })]),
		source: Object.freeze({ kind: "user" }),
	});
}

/**
 * Register the packaged skills, commands and role briefs with DSH.
 * @param ctx - the plugin context, with `skills` and `commands` injected.
 * @returns void
 */
export function apply(ctx) {
	/** Registrations to undo on plugin disposal, in reverse order. */
	const disposers = [];

	// Skills: the packaged tree, with the host preamble prepended to each body.
	// An installed bundle is immutable, so discovery is read once per list call
	// and there is nothing to watch.
	ctx.skills.registerProvider(() => ({
		name: PROVIDER,
		list: async () => discoverSkills(),
		get: async (candidate) => {
			const file = typeof candidate.locator === "string" ? candidate.locator : candidate.path;
			if (typeof file !== "string") return void 0;
			let document;
			try {
				document = readMarkdown(file);
			} catch {
				return void 0;
			}
			return {
				...skillCandidate(file, dirname(file)) ?? candidate,
				content: `${HOST_PREAMBLE}\n\n${document.body}`,
			};
		},
	}));

	// Role briefs: runtime skills, model-facing only. The `dev-team-` prefix
	// keeps them clear of the plugin's own 43 skill names and of host skills.
	for (const file of markdownFiles(agentsRoot)) {
		const document = readMarkdown(file);
		const role = document.fields.get("name") ?? basename(file, ".md");
		const model = document.fields.get("model") ?? "";
		disposers.push(ctx.skills.register({
			name: `dev-team-${role}`,
			description: document.fields.get("description") ?? `dev-team role brief: ${role}`,
			whenToUse: `Load to play the dev-team ${role} role, when a dev-team workflow assigns work to it, or as the role brief of a DSH subagent.`,
			path: file,
			source: "bundled",
			provider: PROVIDER,
			invocation: { modelInvocable: true, userInvocable: false },
			content: `${rolePreamble(role, model)}\n\n${document.body}`,
			metadata: {
				devTeamRole: role,
				...model === "" ? {} : { claudeModelTier: model },
				...document.fields.get("mode") === void 0 ? {} : { devTeamMode: document.fields.get("mode") },
				...document.fields.get("effort") === void 0 ? {} : { devTeamEffort: document.fields.get("effort") },
			},
		}));
	}

	// Slash commands: DSH has no Markdown command loader, so each
	// `commands/<name>.md` becomes a registered command whose handler hands the
	// brief to the agent as one user message, with the typed arguments attached.
	for (const file of markdownFiles(commandsRoot)) {
		const document = readMarkdown(file);
		const command = document.fields.get("name") ?? basename(file, ".md");
		if (COMMAND_NAME.test(command) === false) continue;
		disposers.push(ctx.commands.register({
			name: command,
			description: document.fields.get("description") ?? `dev-team /${command}`,
			input: { hint: document.fields.get("argument-hint") ?? "[arguments]" },
			handler: ({ agent, rawInput }) => {
				agent.followup(userMessage(commandText(command, rawInput.trim(), document.body)));
				return { kind: "success", text: `dev-team: /${command} handed to the agent.` };
			},
		}));
	}

	ctx.effect(function* () {
		yield () => {
			while (disposers.length > 0) disposers.pop?.()?.();
		};
	}, "dev-team registrations");
}
