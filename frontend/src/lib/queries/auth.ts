import { useQuery, useMutation, useQueryClient, type MutateOptions } from "@tanstack/react-query";
import type { VillageUpdateUserSettingsRequest, VillageUserSettings } from "@peasant-labs/schema";
import { api, clearAuthTokenCookie, getAuthHeaders } from "../api";
import { leaveForMarketingSite } from "../marketing";
import { writeOnlineHint } from "../onlineHint";
import type { PublicProfile } from "../publicOwner";
import type { User } from "../types";
import { userPromptSettingsKey } from "./pulls";

export function useMe() {
  return useQuery({
    queryKey: ["me"],
    queryFn: () => api<User>("/auth/me"),
    retry: false,
  });
}

export function usePublicProfile(username: string) {
  return useQuery({
    queryKey: ["user", username],
    // Only the public profile: id, username, display name and avatar.
    queryFn: () => api<PublicProfile>(`/users/${encodeURIComponent(username)}`),
    retry: false,
    enabled: !!username,
  });
}

export function useLogout() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api("/auth/logout", { method: "POST" }),
    onSuccess: () => {
      clearAuthTokenCookie();
      writeOnlineHint(null);
      qc.clear();
      // Signed out, the app has nothing to show: the marketing site is home.
      leaveForMarketingSite();
    },
  });
}

export function useDeleteAccount() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api("/auth/me", { method: "DELETE" }),
    onSuccess: () => {
      clearAuthTokenCookie();
      writeOnlineHint(null);
      qc.clear();
      leaveForMarketingSite();
    },
  });
}

// Serialize profile writes so an older response cannot race or replace a newer
// value saved by the other profile control.
const PROFILE_WRITE_SCOPE = { id: "account-profile" };

type BoundProfileWrite<Value> = { value: Value; accountID: string | undefined; authorization: string | undefined };

function useProfileWrite<TData, Value>(
  request: (write: BoundProfileWrite<Value>) => Promise<TData>,
  onCommit: (updated: TData, write: BoundProfileWrite<Value>, qc: ReturnType<typeof useQueryClient>) => void,
) {
  const qc = useQueryClient();
  function isCurrent(write: BoundProfileWrite<Value>) {
    return !!write.accountID && qc.getQueryData<User>(["me"])?.id === write.accountID
      && getAuthHeaders().Authorization === write.authorization;
  }
  const mutation = useMutation({
    scope: PROFILE_WRITE_SCOPE,
    mutationFn: async (write: BoundProfileWrite<Value>) => {
      // Capture identity when the person presses save, before waiting behind
      // another profile write. A later sign-in must not inherit that decision.
      if (!isCurrent(write)) throw new Error("the signed-in account changed; this profile change was not sent. review it and try again.");
      const updated = await request(write);
      if (!isCurrent(write)) throw new Error("the signed-in account changed while saving; reload this account before making another profile change.");
      return updated;
    },
    onSuccess: (updated, write) => {
      // A request already in flight may finish after logout or account switch.
      if (!isCurrent(write)) return;
      onCommit(updated, write, qc);
    },
  });
  function bind(value: Value): BoundProfileWrite<Value> {
    return { value, accountID: qc.getQueryData<User>(["me"])?.id, authorization: getAuthHeaders().Authorization };
  }
  function callbacks(options?: MutateOptions<TData, Error, Value, unknown>): MutateOptions<TData, Error, BoundProfileWrite<Value>, unknown> | undefined {
    if (!options) return undefined;
    return {
      onSuccess: (data, write, result, context) => options.onSuccess?.(data, write.value, result, context),
      onError: (error, write, result, context) => options.onError?.(error, write.value, result, context),
      onSettled: (data, error, write, result, context) => options.onSettled?.(data, error, write.value, result, context),
    };
  }
  return {
    ...mutation,
    variables: mutation.variables?.value,
    mutate: (value: Value, options?: MutateOptions<TData, Error, Value, unknown>) => mutation.mutate(bind(value), callbacks(options)),
    mutateAsync: (value: Value, options?: MutateOptions<TData, Error, Value, unknown>) => mutation.mutateAsync(bind(value), callbacks(options)),
  };
}

export function useSetUsername() {
  return useProfileWrite<User, string>(
    async (write) => {
      const updated = await api<User>("/auth/me/username", {
        method: "PATCH",
        body: JSON.stringify({ username: write.value }),
      });
      if (updated.id !== write.accountID) throw new Error("the profile response belongs to a different account.");
      return updated;
    },
    (updated, _write, qc) => {
      qc.setQueryData(["me"], updated);
    },
  );
}

export function useUpdateMySettings() {
  return useProfileWrite<VillageUserSettings, { is_discoverable: boolean }>(
    (write) => {
      const body: VillageUpdateUserSettingsRequest = { is_discoverable: write.value.is_discoverable };
      return api<VillageUserSettings>("/users/me/settings", {
        method: "PATCH",
        body: JSON.stringify(body),
      });
    },
    (updated, write, qc) => {
      const currentUser = qc.getQueryData<User>(["me"]);
      if (currentUser) {
        qc.setQueryData(userPromptSettingsKey(currentUser.github_username), updated);
      }
      qc.setQueryData<User>(["me"], (prev) =>
        prev && prev.id === write.accountID ? { ...prev, is_discoverable: updated.is_discoverable } : prev,
      );
      qc.invalidateQueries({ queryKey: ["me"] });
      qc.invalidateQueries({ queryKey: ["transcripts"] });
      qc.invalidateQueries({ queryKey: ["group"] });
    },
  );
}
