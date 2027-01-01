// Minimal JSON Schema validator covering exactly the keywords used in docs/protocol/schema.
// Kept dependency-free so the simulator runs without a build step.
// Supported: type, enum, const, required, properties, additionalProperties(false),
// items, minItems, maxItems, minLength, pattern, minimum, maximum, oneOf, not, $ref (file.json#/$defs/x).

export const SCHEMA_FILES = ['common.json', 'hello.request.json', 'report.request.json', 'response.json', 'error.json'];

export class SchemaSet {
  /** @param {Record<string, object>} byFile e.g. {"response.json": {...}} */
  constructor(byFile) {
    this.byFile = byFile;
  }

  /** Validate `value` against schema file `file`. Returns a list of error strings (empty = valid). */
  validate(file, value) {
    const errors = [];
    this.#check(this.byFile[file], value, '$', file, errors);
    return errors;
  }

  #resolve(ref, currentFile) {
    const [file, frag] = ref.split('#');
    const f = file || currentFile;
    let node = this.byFile[f];
    if (!node) throw new Error('unknown schema ' + f);
    for (const part of (frag || '').split('/').filter(Boolean)) node = node[part];
    return { node, file: f };
  }

  #check(s, v, path, file, errors) {
    if (s === undefined || s === true) return;
    if (s.$ref) {
      const r = this.#resolve(s.$ref, file);
      this.#check(r.node, v, path, r.file, errors);
    }
    if (s.type !== undefined) {
      const types = Array.isArray(s.type) ? s.type : [s.type];
      if (!types.some((t) => typeOk(t, v))) {
        errors.push(`${path}: expected ${types.join('|')}, got ${JSON.stringify(v)}`);
        return;
      }
    }
    if (s.enum && !s.enum.some((e) => e === v)) errors.push(`${path}: ${JSON.stringify(v)} not in ${JSON.stringify(s.enum)}`);
    if ('const' in s && s.const !== v) errors.push(`${path}: expected const ${JSON.stringify(s.const)}`);
    if (typeof v === 'string') {
      if (s.pattern && !new RegExp(s.pattern).test(v)) errors.push(`${path}: "${v}" does not match ${s.pattern}`);
      if (s.minLength !== undefined && v.length < s.minLength) errors.push(`${path}: too short`);
    }
    if (typeof v === 'number') {
      if (s.minimum !== undefined && v < s.minimum) errors.push(`${path}: ${v} < ${s.minimum}`);
      if (s.maximum !== undefined && v > s.maximum) errors.push(`${path}: ${v} > ${s.maximum}`);
    }
    if (Array.isArray(v)) {
      if (s.minItems !== undefined && v.length < s.minItems) errors.push(`${path}: fewer than ${s.minItems} items`);
      if (s.maxItems !== undefined && v.length > s.maxItems) errors.push(`${path}: more than ${s.maxItems} items`);
      if (s.items) v.forEach((item, i) => this.#check(s.items, item, `${path}[${i}]`, file, errors));
    }
    if (v && typeof v === 'object' && !Array.isArray(v)) {
      for (const k of s.required || []) if (!(k in v)) errors.push(`${path}: missing "${k}"`);
      const props = s.properties || {};
      for (const [k, sub] of Object.entries(props)) if (k in v) this.#check(sub, v[k], `${path}.${k}`, file, errors);
      if (s.additionalProperties === false) {
        for (const k of Object.keys(v)) if (!(k in props)) errors.push(`${path}: unexpected "${k}"`);
      }
    }
    if (s.oneOf) {
      const matches = s.oneOf.filter((sub) => {
        const e = [];
        this.#check(sub, v, path, file, e);
        return e.length === 0;
      }).length;
      if (matches !== 1) errors.push(`${path}: matches ${matches} of oneOf (need exactly 1)`);
    }
    if (s.not) {
      const e = [];
      this.#check(s.not, v, path, file, e);
      if (e.length === 0) errors.push(`${path}: must not match ${JSON.stringify(s.not)}`);
    }
  }
}

function typeOk(t, v) {
  switch (t) {
    case 'null': return v === null;
    case 'array': return Array.isArray(v);
    case 'object': return v !== null && typeof v === 'object' && !Array.isArray(v);
    case 'integer': return Number.isInteger(v);
    case 'number': return typeof v === 'number';
    case 'string': return typeof v === 'string';
    case 'boolean': return typeof v === 'boolean';
    default: return false;
  }
}

/** Which schema file applies to a logged exchange. */
export function schemaFor(path, kind, status) {
  if (kind === 'response') return status === 200 ? 'response.json' : 'error.json';
  return path.endsWith('/hello') ? 'hello.request.json' : 'report.request.json';
}

/** Browser loader: fetches the schemas from the repo's docs folder. */
export async function loadSchemas(baseUrl) {
  const byFile = {};
  for (const f of SCHEMA_FILES) {
    const r = await fetch(new URL(f, baseUrl));
    if (!r.ok) throw new Error(`${f}: HTTP ${r.status}`);
    byFile[f] = await r.json();
  }
  return new SchemaSet(byFile);
}
