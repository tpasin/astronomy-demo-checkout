// Copyright 2018 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Linq;
using System.Threading.Tasks;
using Npgsql;
using Microsoft.Extensions.Logging;

namespace cartservice.cartstore
{
    /// <summary>
    /// PostgreSQL cart backup service - backs up cart data to PostgreSQL
    /// Primary cart storage remains Redis, this is for persistence/backup
    /// </summary>
    public class PostgreSQLCartBackup
    {
        private static readonly ActivitySource ActivitySource = new ActivitySource("cartservice.postgresql");
        private readonly string _connectionString;
        private readonly ILogger<PostgreSQLCartBackup> _logger;

        public PostgreSQLCartBackup(ILogger<PostgreSQLCartBackup> logger)
        {
            _logger = logger;
            
            string host = Environment.GetEnvironmentVariable("POSTGRES_HOST") ?? "postgresql";
            string port = Environment.GetEnvironmentVariable("POSTGRES_PORT") ?? "5432";
            string database = Environment.GetEnvironmentVariable("POSTGRES_DB") ?? "boutique";
            string user = Environment.GetEnvironmentVariable("POSTGRES_USER") ?? "boutique_user";
            string password = Environment.GetEnvironmentVariable("POSTGRES_PASSWORD") ?? "boutique_password";

            _connectionString = $"Host={host};Port={port};Database={database};Username={user};Password={password}";
        }

        /// <summary>
        /// Backup cart items to PostgreSQL
        /// </summary>
        public async Task BackupCartAsync(string userId, Hipstershop.Cart cart)
        {
            if (cart == null || cart.Items == null || cart.Items.Count == 0)
            {
                return;
            }

            try
            {
                using (var conn = new NpgsqlConnection(_connectionString))
                {
                    await conn.OpenAsync();
                    
                    foreach (var item in cart.Items)
                    {
                        var query = @"
                            INSERT INTO cart_backup (session_id, product_id, quantity)
                            VALUES (@userId, @productId, @quantity)
                            ON CONFLICT (session_id, product_id) 
                            DO UPDATE SET quantity = @quantity, updated_at = CURRENT_TIMESTAMP
                        ";

                        // Create OpenTelemetry span for database operation
                        using var activity = ActivitySource.StartActivity("db.insert.cart_backup");
                        if (activity != null)
                        {
                            activity.SetTag("db.system", "postgresql");
                            activity.SetTag("db.name", "boutique");
                            activity.SetTag("db.operation", "INSERT");
                            activity.SetTag("db.statement", query);
                            activity.SetTag("net.peer.name", "postgresql");
                            activity.SetTag("db.product_id", item.ProductId);
                            activity.SetKind(ActivityKind.Client);
                        }

                        using (var cmd = new NpgsqlCommand(query, conn))
                        {
                            cmd.Parameters.AddWithValue("userId", userId);
                            cmd.Parameters.AddWithValue("productId", item.ProductId);
                            cmd.Parameters.AddWithValue("quantity", item.Quantity);
                            await cmd.ExecuteNonQueryAsync();
                        }
                    }
                    
                    _logger.LogInformation("Cart backed up to PostgreSQL for user: {UserId}", userId);
                }
            }
            catch (Exception ex)
            {
                _logger.LogWarning(ex, "Failed to backup cart to PostgreSQL for user: {UserId}", userId);
            }
        }

        /// <summary>
        /// Remove cart backup from PostgreSQL
        /// </summary>
        public async Task RemoveCartBackupAsync(string userId)
        {
            try
            {
                using (var conn = new NpgsqlConnection(_connectionString))
                {
                    await conn.OpenAsync();
                    
                    var query = "DELETE FROM cart_backup WHERE session_id = @userId";
                    
                    // Create OpenTelemetry span for database operation
                    using var activity = ActivitySource.StartActivity("db.delete.cart_backup");
                    if (activity != null)
                    {
                        activity.SetTag("db.system", "postgresql");
                        activity.SetTag("db.name", "boutique");
                        activity.SetTag("db.operation", "DELETE");
                        activity.SetTag("db.statement", query);
                        activity.SetTag("net.peer.name", "postgresql");
                        activity.SetKind(ActivityKind.Client);
                    }
                    
                    using (var cmd = new NpgsqlCommand(query, conn))
                    {
                        cmd.Parameters.AddWithValue("userId", userId);
                        await cmd.ExecuteNonQueryAsync();
                    }
                    
                    _logger.LogInformation("Cart backup removed from PostgreSQL for user: {UserId}", userId);
                }
            }
            catch (Exception ex)
            {
                _logger.LogWarning(ex, "Failed to remove cart backup from PostgreSQL for user: {UserId}", userId);
            }
        }

        /// <summary>
        /// Test PostgreSQL connection
        /// </summary>
        public bool Ping()
        {
            try
            {
                using (var conn = new NpgsqlConnection(_connectionString))
                {
                    conn.Open();
                    using (var cmd = new NpgsqlCommand("SELECT 1", conn))
                    {
                        cmd.ExecuteScalar();
                    }
                    return true;
                }
            }
            catch (Exception ex)
            {
                _logger.LogWarning(ex, "PostgreSQL ping failed");
                return false;
            }
        }
    }
}

