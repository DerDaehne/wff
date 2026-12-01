import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { SvelteKitPWA } from '@vite-pwa/sveltekit';
import { defineConfig } from 'vite';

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
			serviceWorker: { register: false } // registration handled by vite-plugin-pwa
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
				// woff2: Barlow (Rekta) must work offline too; five weights, ~110 KB.
				globPatterns: ['**/*.{js,css,html,svg,png,ico,webmanifest,woff2}'],
				// adapter-static writes index.html after this build; kit.adapterFallback's workaround raced under nix build.
				navigateFallback: 'index.html',
				// A content hash (a timestamp broke nix's reproducibility), set by scripts/patch-sw-fallback-revision.mjs.
				additionalManifestEntries: [{ url: 'index.html', revision: '__INDEX_HTML_REVISION__' }]
			}
		})
	]
});
