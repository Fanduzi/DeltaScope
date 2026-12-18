CREATE TABLE BadTable (
    BadCol UInt64,
    bad_wrap Nullable(LowCardinality(String)),
    opt_note Nullable(String),
    req_uuid LowCardinality(UUID),
    raw_body String CODEC(NONE),
    amount Float64
) ENGINE = MergeTree()
ORDER BY BadCol;
