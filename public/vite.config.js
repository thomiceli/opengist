import { defineConfig } from 'vite'
import tailwindcss from "@tailwindcss/vite";
import { resolve } from 'node:path'

export default defineConfig({
    root: './public',
    // relative URLs, so that fonts and files loaded on demand are also found
    // when Opengist is served under a subpath
    base: './',
    plugins: [
        tailwindcss(),
    ],
    resolve: {
        alias: [
            // JupyterLab's stylesheets name packages the webpack way, with a ~
            { find: /^~(?=@)/, replacement: '' },
            // its renderer only takes the HTML sanitizer from apputils, which
            // otherwise brings JupyterLab's interface along, icons included
            { find: /^@jupyterlab\/apputils$/, replacement: resolve(import.meta.dirname, 'ts/sanitizer.ts') },
        ],
    },
    server: {
        // pages come from port 6157, so asset URLs need this server's origin
        origin: 'http://localhost:16157',
        cors: {
            origin: 'http://localhost:6157',
        },
    },
    build: {
        // generate manifest.json in outDir
        outDir: '',
        assetsDir: 'assets',
        manifest: true,
        rollupOptions: {
            // absolute paths, so the dev dependency scanner (which resolves
            // inputs from root) and the build (which resolves from the cwd)
            // both find them
            input: [
                'ts/main.ts',
                'ts/editor.ts',
                'ts/webauthn.ts',
                'ts/auto.ts',
                'ts/light.ts',
                'ts/dark.ts',
                'ts/embed.ts',
            ].map((file) => resolve(import.meta.dirname, file))
        },
        assetsInlineLimit: 0,
    }
})
