-- +goose Up
-- Automatic WhatsApp answers already sent, so each is sent once: "ack:<message id>" after a
-- button tap, "typed:<sender>" at most once a day to someone who types instead of tapping.
-- Only the key and time are kept, never message content.
CREATE TABLE IF NOT EXISTS platform.whatsapp_answers (
    answer_key TEXT PRIMARY KEY CHECK (char_length(answer_key) <= 200),
    sent_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_platform_whatsapp_answers_sent_at ON platform.whatsapp_answers (sent_at);

-- +goose Down
DROP TABLE IF EXISTS platform.whatsapp_answers;
