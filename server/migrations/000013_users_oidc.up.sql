-- an identity provider account signs in to at most one dashboard account (D66)
CREATE UNIQUE INDEX users_oidc_subject_key ON users (oidc_subject) WHERE oidc_subject IS NOT NULL;
