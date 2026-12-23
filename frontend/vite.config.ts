import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { SvelteKitPWA } from '@vite-pwa/sveltekit';
import { createHash } from 'node:crypto';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join, relative } from 'node:path';
import { defineConfig } from 'vite';

// Everything the build output depends on besides node_modules, which pnpm-lock.yaml pins.
const buildInputs = [
	'src',
	'static',
	'scripts',
	'package.json',
	'pnpm-lock.yaml',
	'tsconfig.json',
	'vite.config.ts'
];

/** A hash of the build inputs: kit.version.name defaults to the build time, so two builds of one tree differed. */
function buildInputsHash(): string {
	const hash = createHash('sha256');
	for (const file of buildInputs.flatMap(filesUnder).sort()) {
		hash.update(file).update(readFileSync(join(import.meta.dirname, file)));
	}
	return hash.digest('hex').slice(0, 16);
}

function filesUnder(path: string): string[] {
	const full = join(import.meta.dirname, path);
	if (!statSync(full).isDirectory()) return [path];
	return readdirSync(full, { recursive: true, withFileTypes: true })
		.filter((entry) => entry.isFile())
		.map((entry) => relative(import.meta.dirname, join(entry.parentPath, entry.name)));
}

export default defineConfig({
	server: {
		// One origin in dev too: the backend has no CORS headers, and WebAuthn's origin check needs one origin.
		proxy: {
			'/auth': 'http://127.0.0.1:8080',
			'/api': 'http://127.0.0.1:8080'
		}
	},
	plugins: [
		sveltekit({
			// Root-relative: relative paths resolved the SW URL on /invite/[token] to /invite/sw.js, not /sw.js.
			paths: { relative: false },
			compilerOptions: {
				// Force runes mode for the project, except for libraries. Can be removed in svelte 6.
				runes: ({ filename }) =>
					filename.split(/[/\\]/).includes('node_modules') ? undefined : true
			},
			adapter: adapter({ fallback: 'index.html' }), // SPA fallback for client-side routing
			// The vendored rekta*.js are not ours to type-check (checkJs); Rekta's .d.ts files beside them type them.
			typescript: {
				config: (config) => {
					config.exclude = [...(config.exclude ?? []), '../src/lib/rekta/*.js'];
					return config;
				}
			},
			serviceWorker: { register: false }, // registration handled by vite-plugin-pwa
			version: { name: buildInputsHash() }
		}),
		SvelteKitPWA({
			registerType: 'autoUpdate',
			manifest: {
				name: 'WFF — wir fahren Fahrrad',
				short_name: 'WFF',
				description: 'Self-hosted Radsport-Trainings-Tracker & -Coach',
				// Declared apart from <html lang>: without it the installed app announces itself as English.
				lang: 'de',
				start_url: '/',
				scope: '/',
				display: 'standalone',
				// Read once at install and splash, before app.html's tags load; can't vary by scheme, so light --rk-bg.
				theme_color: '#faf8f4',
				background_color: '#faf8f4',
				icons: [
					{ src: '/icons/icon-192.png', sizes: '192x192', type: 'image/png' },
					{ src: '/icons/icon-512.png', sizes: '512x512', type: 'image/png' },
					{ src: '/icons/icon-512.png', sizes: '512x512', type: 'image/png', purpose: 'maskable' }
				],
				// Android's share sheet; a server route, since catching a multipart POST in the SW needs injectManifest.
				share_target: {
					action: '/share-target',
					method: 'POST',
					enctype: 'multipart/form-data',
					params: {
						files: [
							{
								name: 'file',
								// .fit has no MIME type, so Android reports a generic binary blob; some send the extension.
								accept: ['application/octet-stream', '.fit']
							}
						]
					}
				}
			},
			workbox: {
				// woff2: Figtree (Rekta) must work offline too; two variable files, ~30 KB.
				globPatterns: ['**/*.{js,css,html,svg,png,ico,webmanifest,woff2}'],
				// adapter-static writes index.html after this build; kit.adapterFallback's workaround raced under nix build.
				navigateFallback: 'index.html',
				// A content hash (a timestamp broke nix's reproducibility), set by scripts/patch-sw-fallback-revision.mjs.
				additionalManifestEntries: [{ url: 'index.html', revision: '__INDEX_HTML_REVISION__' }]
			}
		})
	]
});
