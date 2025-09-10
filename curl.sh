#!/usr/bin/env bash
curl -s -X POST "http://127.0.0.1:8080/bid" \
  -H "Content-Type: application/json" \
  --data @test_request.json | jq .
