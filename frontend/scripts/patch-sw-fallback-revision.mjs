// Runs after `vite build`: puts index.html's content hash into the SW's fallback entry (why: vite.config.ts).
import { createHash } from 'node:crypto';
import { readFile, writeFile } from 'node:fs/promises';

const PLACEHOLDER = '__INDEX_HTML_REVISION__';

const indexHtml = await readFile('build/index.html');
const revision = createHash('md5').update(indexHtml).digest('hex');

const swPath = 'build/sw.js';
const sw = await readFile(swPath, 'utf-8');
if (!sw.includes(PLACEHOLDER)) {
	throw new Error(`${PLACEHOLDER} not found in ${swPath} — did the workbox config change?`);
}
await writeFile(swPath, sw.replaceAll(PLACEHOLDER, revision), 'utf-8');
