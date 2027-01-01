// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

export {
  assertBearer,
  bearerGuard,
  requireBearer,
  timingSafeEqualStrings,
  verifyGitHubSignature,
  verifyWebhookRequest,
  type BearerGuard,
  type BearerGuardContext,
  type BearerOptions,
  type WebhookVerifyOptions,
} from "./auth.ts";

export {
  authorizeAdmin,
  createOidcVerifier,
  OIDC_ALLOWED_ALGORITHMS,
  OidcVerificationError,
  type AdminAuthorizationFailure,
  type AdminAuthorizationResult,
  type AdminAuthorizationSuccess,
  type AuthorizeAdminOptions,
  type OidcErrorCode,
  type OidcFetch,
  type OidcIdentity,
  type OidcVerifier,
  type OidcVerifierOptions,
} from "./oidc.ts";

export {
  boolEnv,
  intEnv,
  loadEnvConfig,
  optionalEnv,
  parseLogLevel,
  requireEnv,
  type EnvSource,
} from "./env.ts";

export {
  ApiError,
  badRequest,
  conflict,
  forbidden,
  internal,
  isApiError,
  normalizeError,
  notFound,
  payloadTooLarge,
  sendError,
  serializeError,
  serviceUnavailable,
  toErrorEnvelope,
  tooManyRequests,
  unauthorized,
  type ApiErrorOptions,
  type ErrorEnvelope,
  type NormalizedError,
  type SendErrorOptions,
} from "./errors.ts";

export {
  applySecurityHeaders,
  cacheControl,
  isNotModified,
  isPublicCorsPreflight,
  PUBLIC_CORS_ALLOW_METHODS,
  PUBLIC_CORS_DEFAULT_ALLOW_HEADERS,
  PUBLIC_CORS_MAX_AGE_SECONDS,
  publicCorsHeaders,
  publicCorsPreflightResponse,
  resolvePublicCorsAllowHeaders,
  SECURITY_HEADERS,
  sendConditional,
  strongEtag,
  withPublicCors,
  type CacheControlOptions,
  type ConditionalOptions,
} from "./http.ts";

export {
  createLogger,
  LOG_LEVELS,
  type CreateLoggerOptions,
  type LogFields,
  type Logger,
  type LogLevel,
  type LogWriter,
} from "./log.ts";

export {
  createMetricsRegistry,
  METRICS_CONTENT_TYPE,
  type HttpMetricObservation,
  type MetricsRegistry,
} from "./metrics.ts";

export {
  createRateLimiter,
  rateLimitResponse,
  type RateLimit,
  type RateLimitResult,
  type RateLimiterOptions,
  type TokenBucketRateLimiter,
} from "./ratelimit.ts";

export {
  getRequestId,
  isValidRequestId,
  resolveRequestId,
  type RequestIdSource,
  type RequestState,
} from "./request-context.ts";

export {
  createService,
  type CreateServiceOptions,
  type OpenApiOptions,
  type ReadinessCheck,
  type ServiceDerived,
  type ServiceInstance,
} from "./service.ts";

export {
  installShutdown,
  type InstallShutdownOptions,
  type ShutdownSignalTarget,
  type StoppableApp,
} from "./shutdown.ts";
