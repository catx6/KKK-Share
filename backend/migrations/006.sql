CREATE TABLE IF NOT EXISTS vpn_promotion (
  singleton boolean PRIMARY KEY CHECK (singleton),
  enabled boolean NOT NULL,
  destination text NOT NULL
);
INSERT INTO vpn_promotion(singleton, enabled, destination)
VALUES (true, true, 'https://t.me/VirtualKKK_Bot')
ON CONFLICT (singleton) DO NOTHING;
