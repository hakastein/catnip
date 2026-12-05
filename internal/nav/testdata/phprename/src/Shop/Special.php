<?php

namespace Shop;

class Special extends Cart
{
    public function add(string $item): void
    {
        parent::add($item);
    }
}
