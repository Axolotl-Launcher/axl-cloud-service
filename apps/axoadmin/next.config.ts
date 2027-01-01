import path from "node:path";
import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  output: "standalone",
  poweredByHeader: false,
  serverExternalPackages: ["postgres"],
  // In the monorepo the tracing root is the repository root so the standalone
  // bundle contains the workspace-relative layout (apps/axoadmin/server.js).
  outputFileTracingRoot: path.resolve(process.cwd(), "../.."),
};

export default nextConfig;
