// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

export function GET() {
  return Response.json(
    { status: "ok", service: "axoadmin" },
    { headers: { "cache-control": "no-store" } },
  );
}
