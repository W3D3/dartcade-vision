import { defineConfig } from 'vite'
import { svelte } from '@sveltejs/vite-plugin-svelte'
import tailwindcss from '@tailwindcss/vite'
import path from 'path'

// The built pages go next to the Go code that embeds them (go:embed can't reach outside its package)
const outDir = path.resolve('../go/station/ui')
// The synthetic station (README.md), or a `dartcade-vision-station --listen localhost:8177`, for `npm run dev`
const station = process.env.VISION_STATION ?? 'http://localhost:8177'

export default defineConfig({
  plugins: [tailwindcss(), svelte()],
  resolve: { alias: { $lib: path.resolve('./src/lib') } },
  server: { proxy: { '/api': station, '/cam': station, '/rec': station } },
  build: {
    outDir,
    emptyOutDir: false, // missing.html stays
    rollupOptions: {
      input: { station: 'station.html', label: 'label.html' },
      output: {
        entryFileNames: 'assets/[name].js',
        chunkFileNames: 'assets/[name].js',
        assetFileNames: 'assets/[name][extname]',
        // What both pages use (Svelte, zod, src/lib) in one chunk
        manualChunks: id => (/\/src\/(station|label)\/|\.html$/.test(id) ? undefined : 'shared'),
      },
    },
  },
})
