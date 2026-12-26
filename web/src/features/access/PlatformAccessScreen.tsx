import { useQueryClient } from "@tanstack/react-query";
import {
  useAssignPlatformRoleMutation,
  usePlatformGrantsQuery,
  useRevokePlatformRoleMutation,
  useSearchUsersQuery
} from "../../api/queries";
import { queryKeys } from "../../api/queryKeys";
import { useAuth } from "../../auth/AuthContext";
import { useTenantID } from "../../auth/useTenantID";
import PageHeader from "../../shared/PageHeader";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import AccessList from "./AccessList";
import { PLATFORM_ROLES } from "./roles";

// /access: who holds a platform role (admin, editor, viewer), on the same
// AccessList as a stack's Access page. Behind can_manage_platform_access.
export default function PlatformAccessScreen() {
  const tenantID = useTenantID();
  const grants = usePlatformGrantsQuery(tenantID);
  const assign = useAssignPlatformRoleMutation(tenantID);
  const revoke = useRevokePlatformRoleMutation(tenantID);
  const me = useAuth().me;
  const queryClient = useQueryClient();
  const boundary = useQueryErrorBoundary(grants.error);
  // No stack: the platform search, over everyone who has signed in.
  const useSearch = (query: string) => useSearchUsersQuery(tenantID, "", query);

  // A platform role decides /v1/me's global capabilities: your own role
  // changed, so re-read them, and losing your admin takes Access and Create
  // stack away without a reload, turning this page into its refusal.
  const onOwnAccessChanged = () => void queryClient.invalidateQueries({ queryKey: queryKeys.me });

  if (boundary !== null) return <>{boundary}</>;

  return (
    <section className="mx-auto max-w-260">
      <PageHeader title="Access" />
      <AccessList
        roles={PLATFORM_ROLES}
        copy={{
          access: "platform access",
          where: "on the platform",
          listLabel: "People with platform access",
          loadError: "Something went wrong while loading who has platform access.",
          emptyTitle: "No one has a platform role yet"
        }}
        grants={grants.data}
        status={grants.status}
        error={grants.error}
        onRetry={() => void grants.refetch()}
        meSub={me?.sub}
        useSearch={useSearch}
        assign={(userSub, role) => assign.mutateAsync({ userSub, role })}
        revoke={(userSub) => revoke.mutateAsync(userSub)}
        onOwnAccessChanged={onOwnAccessChanged}
      />
    </section>
  );
}
