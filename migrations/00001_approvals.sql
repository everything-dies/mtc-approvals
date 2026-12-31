-- +goose Up
SET LOCAL ROLE service_contracts_owner;
CREATE TABLE public.approval_policies (
 tenant text NOT NULL DEFAULT current_setting('app.tenant', true), id text NOT NULL, version integer NOT NULL,
 name text NOT NULL, priority integer NOT NULL, enabled boolean NOT NULL, spec_json jsonb NOT NULL,
 updated_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (tenant, id)
);
SELECT public.tenant_table('public.approval_policies');
ALTER TABLE public.approval_policies FORCE ROW LEVEL SECURITY;
CREATE TABLE public.approval_chains (
 tenant text NOT NULL DEFAULT current_setting('app.tenant', true), run_id text NOT NULL, version bigint NOT NULL DEFAULT 1,
 policy_id text NOT NULL, policy_version integer NOT NULL, payload_hash text NOT NULL,
 initiator_principal text NOT NULL, initiator_owner_id text NOT NULL, spec_json jsonb NOT NULL,
 current_stage integer NOT NULL, status text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (tenant, run_id)
);
SELECT public.tenant_table('public.approval_chains');
ALTER TABLE public.approval_chains FORCE ROW LEVEL SECURITY;
CREATE TABLE public.approval_votes (
 tenant text NOT NULL DEFAULT current_setting('app.tenant', true), run_id text NOT NULL, stage text NOT NULL,
 actor_principal text NOT NULL, actor_user_id text NOT NULL, actor_owner_id text NOT NULL,
 decision text NOT NULL, comment text NOT NULL, created_at timestamptz NOT NULL,
 PRIMARY KEY (tenant, run_id, actor_principal),
 FOREIGN KEY (tenant, run_id) REFERENCES public.approval_chains (tenant, run_id)
);
SELECT public.tenant_table('public.approval_votes');
ALTER TABLE public.approval_votes FORCE ROW LEVEL SECURITY;
RESET ROLE;
-- +goose Down
SET LOCAL ROLE service_contracts_owner;
DROP TABLE public.approval_votes;
DROP TABLE public.approval_chains;
DROP TABLE public.approval_policies;
RESET ROLE;
