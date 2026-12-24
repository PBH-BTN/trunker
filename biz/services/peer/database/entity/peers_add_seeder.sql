ALTER TABLE `peers` ADD COLUMN `seeder` boolean NOT NULL DEFAULT false COMMENT 'Effective completion state';
UPDATE `peers` SET `seeder` = true WHERE `left` = 0 AND `event` <> 2;
