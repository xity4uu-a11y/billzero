#!/usr/bin/env node
import fs from "node:fs";
import path from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, "..");
const pluginsDir = process.argv[2]
  ? path.resolve(process.cwd(), process.argv[2])
  : path.join(repoRoot, "plugins");

const schemaPath = path.join(pluginsDir, "schema.json");
if (!fs.existsSync(schemaPath)) {
  console.error(`FAIL: Missing schema file at ${schemaPath}`);
  process.exit(1);
}

const schema = JSON.parse(fs.readFileSync(schemaPath, "utf8"));
const requiredKeys = schema.required ?? [];
const allowedTopKeys = new Set(Object.keys(schema.properties ?? {}));
const idRegex = new RegExp(schema.properties.id.pattern);
const versionRegex = new RegExp(schema.properties.version.pattern);
const allowedCategories = new Set(schema.properties.category.enum);
const allowedPermissions = new Set(schema.properties.permissions.items.enum);
const allowedHookEvents = new Set(
  schema.properties.hooks.items.properties.event.enum
);
const allowedHookKeys = new Set(
  Object.keys(schema.properties.hooks.items.properties)
);

const manifestFiles = fs
  .readdirSync(pluginsDir)
  .filter((f) => f.endsWith(".json") && f !== "schema.json")
  .sort();

if (manifestFiles.length === 0) {
  console.error(`FAIL: No plugin manifests found in ${pluginsDir}`);
  process.exit(1);
}

const seenIds = new Map();
let passCount = 0;
let failCount = 0;

for (const file of manifestFiles) {
  const fullPath = path.join(pluginsDir, file);
  const errors = [];
  let data;

  try {
    data = JSON.parse(fs.readFileSync(fullPath, "utf8"));
  } catch (err) {
    errors.push(`JSON parse error: ${err.message}`);
  }

  if (data && typeof data === "object" && !Array.isArray(data)) {
    for (const key of requiredKeys) {
      if (!(key in data)) {
        errors.push(`Missing required field "${key}"`);
      }
    }
    for (const key of Object.keys(data)) {
      if (!allowedTopKeys.has(key)) {
        errors.push(`Unknown top-level field "${key}"`);
      }
    }
    if (typeof data.id !== "string" || !idRegex.test(data.id)) {
      errors.push(`Invalid id "${data.id}"`);
    } else if (seenIds.has(data.id)) {
      errors.push(`Duplicate id "${data.id}" (already in ${seenIds.get(data.id)})`);
    } else {
      seenIds.set(data.id, file);
    }

    if (typeof data.name !== "string" || data.name.length < 3 || data.name.length > 80) {
      errors.push("name must be 3..80 characters");
    }
    if (typeof data.version !== "string" || !versionRegex.test(data.version)) {
      errors.push(`Invalid semver version "${data.version}"`);
    }
    if (!allowedCategories.has(data.category)) {
      errors.push(`Unsupported category "${data.category}"`);
    }
    if (typeof data.author !== "string" || data.author.length < 2 || data.author.length > 80) {
      errors.push("author must be 2..80 characters");
    }
    if (
      typeof data.description !== "string" ||
      data.description.length < 10 ||
      data.description.length > 280
    ) {
      errors.push("description must be 10..280 characters");
    }
    if (typeof data.enabled_by_default !== "boolean") {
      errors.push("enabled_by_default must be a boolean");
    }

    if (!Array.isArray(data.permissions) || data.permissions.length === 0) {
      errors.push("permissions must be a non-empty array");
    } else {
      const seenPerm = new Set();
      for (const perm of data.permissions) {
        if (!allowedPermissions.has(perm)) {
          errors.push(`Unsupported permission "${perm}"`);
        }
        if (seenPerm.has(perm)) {
          errors.push(`Duplicate permission "${perm}"`);
        }
        seenPerm.add(perm);
      }
    }

    if (
      !data.config ||
      typeof data.config !== "object" ||
      Array.isArray(data.config) ||
      Object.keys(data.config).length === 0
    ) {
      errors.push("config must be a non-empty object");
    }

    if (!Array.isArray(data.hooks) || data.hooks.length === 0) {
      errors.push("hooks must be a non-empty array");
    } else {
      data.hooks.forEach((h, idx) => {
        if (!h || typeof h !== "object" || Array.isArray(h)) {
          errors.push(`hooks[${idx}] must be an object`);
          return;
        }
        for (const k of Object.keys(h)) {
          if (!allowedHookKeys.has(k)) {
            errors.push(`hooks[${idx}] contains unknown field "${k}"`);
          }
        }
        if (!allowedHookEvents.has(h.event)) {
          errors.push(`hooks[${idx}].event "${h.event}" is not supported`);
        }
        if (typeof h.action !== "string" || h.action.length < 3 || h.action.length > 80) {
          errors.push(`hooks[${idx}].action must be 3..80 characters`);
        }
      });
    }
  } else if (errors.length === 0) {
    errors.push("Manifest root must be a JSON object");
  }

  if (errors.length === 0) {
    passCount++;
    console.log(`PASS  ${file} (${data.id}@${data.version} [${data.category}])`);
  } else {
    failCount++;
    console.error(`FAIL  ${file}`);
    for (const e of errors) {
      console.error(`      - ${e}`);
    }
  }
}

console.log(`\nSummary: ${passCount}/${manifestFiles.length} PASS`);
process.exit(failCount > 0 ? 1 : 0);
