#!/usr/bin/env node
/**
 */

const fs = require('fs');
const path = require('path');

const rootDir = path.join(__dirname, '..');
const frontendDistPath = path.join(rootDir, 'frontend', 'dist');
const backendDistPath = path.join(rootDir, 'backend', 'dist');

console.log('\n📦 Post-build verification...\n');

const frontendIndexPath = path.join(frontendDistPath, 'index.html');
if (fs.existsSync(frontendIndexPath)) {
  console.log('✅ Frontend build succeeded: frontend/dist/');

  const files = fs.readdirSync(frontendDistPath, { recursive: true });
  console.log(`   File count: ${files.length}`);
} else {
  console.warn('⚠️  Frontend build output not found: frontend/dist/index.html');
  console.warn('   The frontend web UI may not be available');
}

const backendServerPath = path.join(backendDistPath, 'server.js');
if (fs.existsSync(backendServerPath)) {
  console.log('✅ Backend build succeeded: backend/dist/');
} else {
  console.warn('⚠️  Backend build output not found: backend/dist/server.js');
}

console.log('\n💡 Deployment tips:');
console.log('   • Docker deployment: frontend assets are copied to /app/frontend/dist');
console.log('   • Local run: run "bun run start" from the project root');
console.log('   • Frontend 404: check that frontend/dist exists');
console.log('\n🚀 Build verification complete!\n');
