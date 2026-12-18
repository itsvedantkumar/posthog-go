---
"posthog-go": patch
---

`$feature_flag_called` events for a locally evaluated flag now carry `$feature_flag_id` and `$feature_flag_version` from the flag definition that produced the value, as events for remotely evaluated flags already did. This covers `GetFeatureFlag`, `IsFeatureEnabled`, `GetFeatureFlagResult`, `GetFeatureFlagPayload` and reads from an `EvaluateFlags` snapshot. A definition without an integer `id` or `version` leaves that property out.
