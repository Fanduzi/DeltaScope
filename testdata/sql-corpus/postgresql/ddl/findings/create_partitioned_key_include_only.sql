CREATE TABLE app.probe (a int, b int, PRIMARY KEY(a) INCLUDE(b)) PARTITION BY RANGE(b);
