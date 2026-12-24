import { cpSync } from 'node:fs'
import { resolve } from 'node:path'
import { pathToFileURL } from 'node:url'

// Next's standalone server expects assets beside the generated server entry.
cpSync('public', '.next/standalone/public', { recursive: true })
cpSync('.next/static', '.next/standalone/.next/static', { recursive: true })
process.env.PORT ||= '3001'
process.env.HOSTNAME = process.env.FEOK_BIND_HOST || '127.0.0.1'
await import(pathToFileURL(resolve('.next/standalone/server.js')).href)
