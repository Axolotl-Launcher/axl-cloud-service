// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { NextResponse } from "next/server";
import { authFailure, getAdminSession } from "@/lib/auth/access";

export async function GET(request: Request) {
  try {
    return NextResponse.json(await getAdminSession(request.headers), {
      headers: { "cache-control": "private, no-store" },
    });
  } catch (error) {
    return authFailure(error, request.headers);
  }
}
