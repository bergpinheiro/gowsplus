-- What the phone says about archived chats, kept to tell when a new message takes a chat out of the archive
CREATE TABLE gows_chat_archive
(
    -- Chat JID, as the phone indexes it (LID for 1:1 chats)
    jid VARCHAR(100) NOT NULL,
    archived BOOLEAN NOT NULL,
    -- Last message the archive covers, unix seconds
    range_timestamp BIGINT NOT NULL,
    -- Last change, unix seconds
    timestamp BIGINT NOT NULL,
    -- Chat archive data (JSON)
    data TEXT NOT NULL,
    PRIMARY KEY (jid)
);

-- Account settings sent by the phone
CREATE TABLE gows_setting
(
    name VARCHAR(100) NOT NULL,
    -- Last change, unix seconds
    timestamp BIGINT NOT NULL,
    -- Setting data (JSON)
    data TEXT NOT NULL,
    PRIMARY KEY (name)
);
