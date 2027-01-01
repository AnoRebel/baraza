/*
What a device's registration for notifications was made with, a session or an
API token, and ends with.

One made before this was written down says so instead, with when this was. It
stays for as long as its person has a session from before then, in the same
kind of browser, that could have made it, which is no longer than sessions last.
The next time that browser opens the application it is tied to its own session.
*/
ALTER TABLE push_subscriptions
  ADD COLUMN session_id  UUID REFERENCES sessions (id) ON DELETE CASCADE,
  ADD COLUMN token_id    UUID REFERENCES api_tokens (id) ON DELETE CASCADE,
  ADD COLUMN made_before TIMESTAMPTZ;

UPDATE push_subscriptions SET made_before = now();

ALTER TABLE push_subscriptions
  ADD CONSTRAINT push_subscriptions_made_with
    CHECK (num_nonnulls(session_id, token_id, made_before) = 1);

CREATE INDEX push_subscriptions_session_idx ON push_subscriptions (session_id);
CREATE INDEX push_subscriptions_token_idx ON push_subscriptions (token_id);

/*
The registrations whose session or token is not over, and may be sent to. A
token is sent notifications only where its scope holds channel.read, and nobody
whose account is suspended is.

The kind of browser is its name with the numbers left out, since a browser
updates between signing in and being registered.
*/
CREATE VIEW live_push_subscriptions AS
SELECT push.id, push.user_id
FROM push_subscriptions push
JOIN users person ON person.id = push.user_id
WHERE (person.suspended_at IS NULL OR person.suspended_until <= now())
  AND (
    EXISTS (
      SELECT 1 FROM sessions session
      WHERE session.user_id = push.user_id
        AND session.revoked_at IS NULL AND session.expires_at > now()
        AND (session.id = push.session_id
          OR (session.created_at <= push.made_before
            AND regexp_replace(session.user_agent, '[0-9]+', '', 'g')
              = regexp_replace(push.user_agent, '[0-9]+', '', 'g')))
    )
    OR EXISTS (
      SELECT 1 FROM api_tokens token
      WHERE token.id = push.token_id AND token.user_id = push.user_id
        AND token.revoked_at IS NULL
        AND (token.expires_at IS NULL OR token.expires_at > now())
        AND token.scope @> '["channel.read"]'
    )
  );
